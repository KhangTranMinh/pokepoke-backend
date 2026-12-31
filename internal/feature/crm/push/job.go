package push

// Mỗi topic một vòng lặp: ngủ tới mốc giờ kế tiếp (00:00 UTC + k × interval), chọn Pokémon, gửi FCM.
//
// Điểm cần để ý: server có thể restart bất cứ lúc nào (mỗi lần deploy). Để không gửi trùng, job GHI vào DB
// "mốc này đã xử lý" trước rồi mới gửi. Đổi lại, nếu chết đúng giữa hai bước thì mất một tin; với push
// giải trí thì mất một tin tốt hơn gửi hai lần.

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// Job constants (docs/design.md §8a).
const (
	// MessageType is the `type` of the data payload (api.md §10.3).
	MessageType = "random_pokemon"
	// CollapseKey keeps only the newest message for an offline device.
	CollapseKey = "random_pokemon"

	maxGrace       = 15 * time.Minute
	retention      = 30 * 24 * time.Hour
	maxRetries     = 3
	defaultBackoff = time.Second
)

// Topic is one FCM topic with its send interval.
type Topic struct {
	Name     string
	Interval time.Duration // >= 1 minute, divides 24 hours
}

// Repo is the persistence the job needs (implemented by *db.DB).
type Repo interface {
	PickPushPokemon(ctx context.Context, topic string) (db.PushPokemon, bool, error)
	BeginPushSend(ctx context.Context, topic string, slotAt, pokemonID, nowMillis int64) (bool, error)
	FinishPushSend(ctx context.Context, topic string, slotAt int64, status, messageID string, nowMillis int64) error
	DeletePushSendsBefore(ctx context.Context, beforeMillis int64) (int64, error)
}

// RandomPokemonJob sends one random Pokémon per slot to each topic. Slots are
// 00:00 UTC + k × interval; a (topic, slot) is recorded before sending, so a
// restart never sends the same slot twice (a crash loses a message rather than
// duplicating it).
type RandomPokemonJob struct {
	Repo         Repo
	Sender       Sender
	Clock        clock.Clock
	Topics       []Topic
	ImageBaseURL string // PUBLIC_IMAGE_BASE_URL, no trailing slash
	Log          *slog.Logger
	// Status, when set, receives every slot run (one job per topic) for the dashboard.
	Status *jobstatus.Registry

	// Backoff is the first retry delay, doubled each time (default 1s).
	Backoff time.Duration
	// Wait sleeps for d or until ctx is done (default: a timer). Tests replace it.
	Wait func(ctx context.Context, d time.Duration) error
}

// JobName is the job name of a topic on the /admin dashboard.
func JobName(topic string) string { return "push " + topic }

// SlotAt returns the latest slot at or before now: 00:00 UTC of now's day plus
// a whole number of intervals.
//
// Chia số nguyên bị cắt phần dư: (đã qua / interval) * interval = mốc gần nhất không vượt quá now.
func SlotAt(now time.Time, interval time.Duration) time.Time {
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return midnight.Add(now.Sub(midnight) / interval * interval)
}

// Grace is how late after a slot a message may still be sent:
// min(interval / 2, 15 minutes).
func Grace(interval time.Duration) time.Duration {
	return min(interval/2, maxGrace)
}

// Run blocks until ctx is cancelled; one goroutine per topic, all awaited
// before it returns. Run it in a goroutine and wait for it before closing the
// database.
func (j *RandomPokemonJob) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, t := range j.Topics {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j.runTopic(ctx, t)
		}()
	}
	wg.Wait()
}

func (j *RandomPokemonJob) runTopic(ctx context.Context, t Topic) {
	j.Status.Register(JobName(t.Name))
	for {
		j.process(ctx, t)
		// Sleep until the next slot (looping in case the wait ends early).
		next := SlotAt(j.Clock.Now(), t.Interval).Add(t.Interval)
		j.Status.SetNext(JobName(t.Name), next)
		for j.Clock.Now().Before(next) {
			if err := j.wait(ctx, next.Sub(j.Clock.Now())); err != nil {
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// process handles the current slot of t: send it unless it is too late.
func (j *RandomPokemonJob) process(ctx context.Context, t Topic) {
	now := j.Clock.Now()
	slot := SlotAt(now, t.Interval)
	j.cleanup(ctx, now)
	if late := now.Sub(slot); late > Grace(t.Interval) {
		j.Log.InfoContext(ctx, "push slot missed, waiting for the next", "topic", t.Name, "slot", slot.Format(time.RFC3339), "late", late.String())
		return
	}
	j.Status.Start(JobName(t.Name))
	err := j.sendSlot(ctx, t, slot)
	j.Status.Finish(JobName(t.Name), err)
}

func (j *RandomPokemonJob) cleanup(ctx context.Context, now time.Time) {
	n, err := j.Repo.DeletePushSendsBefore(ctx, now.Add(-retention).UnixMilli())
	switch {
	case ctx.Err() != nil:
	case err != nil:
		j.Log.ErrorContext(ctx, "push cleanup failed", "error", err)
	case n > 0:
		j.Log.InfoContext(ctx, "old push sends deleted", "count", n)
	}
}

// sendSlot handles one slot. The returned error is only for the dashboard (it
// is already logged): nil when the slot was sent or was already handled.
func (j *RandomPokemonJob) sendSlot(ctx context.Context, t Topic, slot time.Time) error {
	log := j.Log.With("topic", t.Name, "slot", slot.Format(time.RFC3339))
	p, ok, err := j.Repo.PickPushPokemon(ctx, t.Name)
	switch {
	case ctx.Err() != nil:
		return nil
	case err != nil:
		log.ErrorContext(ctx, "push: pick pokemon failed", "error", err)
		return err
	case !ok:
		log.WarnContext(ctx, "push slot skipped: catalog is empty")
		return errors.New("slot skipped: catalog is empty")
	}
	created, err := j.Repo.BeginPushSend(ctx, t.Name, slot.UnixMilli(), p.ID, j.Clock.Now().UnixMilli())
	switch {
	case ctx.Err() != nil:
		return nil
	case err != nil:
		log.ErrorContext(ctx, "push: record slot failed", "error", err)
		return err
	case !created:
		log.DebugContext(ctx, "push slot already handled")
		return nil
	}

	_, thumb := pokemon.ImageURLs(j.ImageBaseURL, p.ID, p.ImageStatus)
	msg := Message{
		Topic: t.Name,
		Data: map[string]string{
			"type":        MessageType,
			"pokemonId":   strconv.FormatInt(p.ID, 10),
			"pokemonName": p.Name,
			"imageUrl":    thumb,
			"slotAt":      slot.Format(time.RFC3339),
		},
		TTL:         t.Interval,
		CollapseKey: CollapseKey,
	}
	// Retries stop at the end of the slot window. The window is measured with
	// the injected Clock (a relative timeout), not as an absolute wall-clock
	// deadline, so a fake clock in tests behaves like the real one.
	sendCtx, cancel := context.WithTimeout(ctx, slot.Add(t.Interval).Sub(j.Clock.Now()))
	id, err := j.sendWithRetry(sendCtx, msg, slot.Add(t.Interval))
	cancel()

	// The slot row must be finished even while shutting down.
	finishCtx := context.WithoutCancel(ctx)
	status, mid := db.PushSent, id
	if err != nil {
		status, mid = db.PushFailed, ""
		log.ErrorContext(ctx, "push failed", "pokemonId", p.ID, "error", err)
	} else {
		log.InfoContext(ctx, "push sent", "pokemonId", p.ID, "messageId", id)
	}
	if ferr := j.Repo.FinishPushSend(finishCtx, t.Name, slot.UnixMilli(), status, mid, j.Clock.Now().UnixMilli()); ferr != nil {
		log.ErrorContext(ctx, "push: update slot failed", "error", ferr)
		return errors.Join(err, ferr)
	}
	return err
}

// sendWithRetry sends m; ErrPermanent is not retried, anything else is retried
// up to maxRetries times with doubling backoff while the slot window (end, by the injected Clock) allows.
//
// Chờ 1 s, 2 s, 4 s giữa các lần (exponential backoff). Lỗi 4xx (sai topic, sai quyền) thì gửi lại cũng vô ích.
func (j *RandomPokemonJob) sendWithRetry(ctx context.Context, m Message, end time.Time) (string, error) {
	backoff := j.Backoff
	if backoff <= 0 {
		backoff = defaultBackoff
	}
	var lastErr error
	for attempt := 0; ; attempt++ {
		id, err := j.Sender.Send(ctx, m)
		if err == nil {
			return id, nil
		}
		lastErr = err
		if errors.Is(err, ErrPermanent) || attempt >= maxRetries {
			return "", lastErr
		}
		if j.Clock.Now().Add(backoff).After(end) {
			return "", lastErr // no time left in this slot
		}
		if werr := j.wait(ctx, backoff); werr != nil {
			return "", lastErr
		}
		backoff *= 2
	}
}

func (j *RandomPokemonJob) wait(ctx context.Context, d time.Duration) error {
	if j.Wait != nil {
		return j.Wait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
