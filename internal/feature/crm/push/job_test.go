package push

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeSender records messages; errs are returned one per call (then success).
type fakeSender struct {
	mu   sync.Mutex
	sent []Message
	errs []error
	n    int
}

func (s *fakeSender) Send(_ context.Context, m Message) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		if err != nil {
			return "", err
		}
	}
	s.sent = append(s.sent, m)
	return fmt.Sprintf("projects/p/messages/%d", s.n), nil
}

func (s *fakeSender) messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.sent...)
}

func (s *fakeSender) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

type rig struct {
	db     *db.DB
	clock  *fakeClock
	sender *fakeSender
	job    *RandomPokemonJob
	waits  []time.Duration
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// newRig opens a migrated temp database with `catalog` visible Pokémon (ids 1..catalog).
func newRig(t *testing.T, now string, catalog int, topics ...Topic) *rig {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if catalog > 0 {
		items := make([]db.CatalogItem, catalog)
		for i := range items {
			items[i] = db.CatalogItem{ID: int64(i + 1), Name: fmt.Sprintf("mon-%d", i+1)}
		}
		if err := d.ApplyCatalog(t.Context(), items, 1); err != nil {
			t.Fatal(err)
		}
	}
	r := &rig{db: d, clock: &fakeClock{now: utc(now)}, sender: &fakeSender{}}
	r.job = &RandomPokemonJob{
		Repo: d, Sender: r.sender, Clock: r.clock, Topics: topics,
		ImageBaseURL: "https://img.test/images",
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff:      time.Second,
		// Wait never sleeps: it only moves the fake clock.
		Wait: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			r.waits = append(r.waits, d)
			r.clock.Advance(d)
			return nil
		},
	}
	return r
}

func (r *rig) rows(t *testing.T, topic string) (statuses []string, ids []int64) {
	t.Helper()
	rows, err := r.db.Read.QueryContext(t.Context(), `SELECT status, pokemon_id FROM push_sends WHERE topic = ? ORDER BY slot_at`, topic)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		var id int64
		if err := rows.Scan(&s, &id); err != nil {
			t.Fatal(err)
		}
		statuses, ids = append(statuses, s), append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return statuses, ids
}

var sixHours = Topic{Name: "random-pokemon-dev", Interval: 6 * time.Hour}

func TestSlotAt(t *testing.T) {
	tests := []struct {
		name     string
		now      string
		interval time.Duration
		want     string
	}{
		{"6h before first slot of the day", "2026-12-10T05:59:59Z", 6 * time.Hour, "2026-12-10T00:00:00Z"},
		{"6h exactly on a slot", "2026-12-10T06:00:00Z", 6 * time.Hour, "2026-12-10T06:00:00Z"},
		{"6h last slot of the day", "2026-12-10T23:59:59Z", 6 * time.Hour, "2026-12-10T18:00:00Z"},
		{"6h just after midnight UTC", "2026-12-11T00:00:01Z", 6 * time.Hour, "2026-12-11T00:00:00Z"},
		{"5m inside a slot", "2026-12-10T13:07:30Z", 5 * time.Minute, "2026-12-10T13:05:00Z"},
		{"5m crossing midnight", "2026-12-10T23:59:00Z", 5 * time.Minute, "2026-12-10T23:55:00Z"},
		{"non-UTC input is read as UTC", "2026-12-10T07:30:00+07:00", 6 * time.Hour, "2026-12-10T00:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SlotAt(utc(tt.now), tt.interval); !got.Equal(utc(tt.want)) {
				t.Errorf("SlotAt = %s, want %s", got.Format(time.RFC3339), tt.want)
			}
		})
	}
}

func TestGrace(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{
		time.Minute: 30 * time.Second, 5 * time.Minute: 150 * time.Second,
		30 * time.Minute: 15 * time.Minute, 6 * time.Hour: 15 * time.Minute,
	} {
		if got := Grace(in); got != want {
			t.Errorf("Grace(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestProcess_StartupWithinGraceSendsCurrentSlot(t *testing.T) {
	r := newRig(t, "2026-12-10T06:14:59Z", 10, sixHours)
	r.job.process(t.Context(), sixHours)

	msgs := r.sender.messages()
	if len(msgs) != 1 {
		t.Fatalf("sent %d messages, want 1", len(msgs))
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 1 || st[0] != db.PushSent {
		t.Errorf("rows = %v, want one sent", st)
	}
}

func TestProcess_StartupAfterGraceWaitsForNextSlot(t *testing.T) {
	r := newRig(t, "2026-12-10T06:15:01Z", 10, sixHours)
	r.job.process(t.Context(), sixHours)

	if r.sender.calls() != 0 {
		t.Fatal("a slot missed by more than min(interval/2, 15m) must not be sent")
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 0 {
		t.Errorf("rows = %v, want none", st)
	}
}

func TestProcess_ShortIntervalGraceIsHalfTheInterval(t *testing.T) {
	five := Topic{Name: "random-pokemon-dev", Interval: 5 * time.Minute}
	late := newRig(t, "2026-12-10T10:02:31Z", 10, five)
	late.job.process(t.Context(), five)
	if late.sender.calls() != 0 {
		t.Error("2m31s after a 5m slot is past interval/2")
	}
	ok := newRig(t, "2026-12-10T10:02:29Z", 10, five)
	ok.job.process(t.Context(), five)
	if ok.sender.calls() != 1 {
		t.Error("2m29s after a 5m slot is within interval/2")
	}
}

func TestProcess_PayloadMatchesContract(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 1, sixHours)
	if _, err := r.db.Write.ExecContext(t.Context(), `UPDATE pokemon SET image_status='cached' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	r.job.process(t.Context(), sixHours)

	msgs := r.sender.messages()
	if len(msgs) != 1 {
		t.Fatalf("sent %d messages", len(msgs))
	}
	m := msgs[0]
	want := map[string]string{
		"type": "random_pokemon", "pokemonId": "1", "pokemonName": "mon-1",
		"imageUrl": "https://img.test/images/thumb/1.png", "slotAt": "2026-12-10T06:00:00Z",
	}
	if len(m.Data) != len(want) {
		t.Errorf("data = %v", m.Data)
	}
	for k, v := range want {
		if m.Data[k] != v {
			t.Errorf("data[%s] = %q, want %q", k, m.Data[k], v)
		}
	}
	if m.Topic != sixHours.Name || m.TTL != 6*time.Hour || m.CollapseKey != "random_pokemon" {
		t.Errorf("message = %+v", m)
	}
}

func TestProcess_PendingImageUsesPlaceholder(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 1, sixHours)
	r.job.process(t.Context(), sixHours)
	if got := r.sender.messages()[0].Data["imageUrl"]; got != "https://img.test/images/placeholder.png" {
		t.Errorf("imageUrl = %q", got)
	}
}

func TestProcess_RecordsMessageID(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	r.job.process(t.Context(), sixHours)
	var status, mid string
	if err := r.db.Read.QueryRowContext(t.Context(), `SELECT status, message_id FROM push_sends`).Scan(&status, &mid); err != nil {
		t.Fatal(err)
	}
	if status != "sent" || mid != "projects/p/messages/1" {
		t.Errorf("status=%q message_id=%q", status, mid)
	}
}

func TestProcess_NoDuplicateWhenSlotAlreadyRecorded(t *testing.T) {
	for _, status := range []string{db.PushPending, db.PushSent, db.PushFailed} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t, "2026-12-10T06:01:00Z", 5, sixHours)
			slot := utc("2026-12-10T06:00:00Z").UnixMilli()
			if _, err := r.db.Write.ExecContext(t.Context(),
				`INSERT INTO push_sends (topic, slot_at, pokemon_id, status, created_at, updated_at) VALUES (?, ?, 1, ?, 1, 1)`,
				sixHours.Name, slot, status); err != nil {
				t.Fatal(err)
			}
			r.job.process(t.Context(), sixHours)
			if r.sender.calls() != 0 {
				t.Errorf("slot with a %s row was sent again", status)
			}
			if st, _ := r.rows(t, sixHours.Name); len(st) != 1 || st[0] != status {
				t.Errorf("rows = %v, the existing row must stay unchanged", st)
			}
		})
	}
}

func TestProcess_RestartInSameSlotSendsOnce(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:10Z", 5, sixHours)
	r.job.process(t.Context(), sixHours)
	r.clock.Advance(time.Minute) // "restart" one minute later
	r.job.process(t.Context(), sixHours)
	if r.sender.calls() != 1 {
		t.Errorf("sent %d times in one slot", r.sender.calls())
	}
}

func TestProcess_TopicsAreIndependent(t *testing.T) {
	other := Topic{Name: "random-pokemon-qa", Interval: 6 * time.Hour}
	r := newRig(t, "2026-12-10T06:00:00Z", 5, sixHours, other)
	r.job.process(t.Context(), sixHours)
	r.job.process(t.Context(), other)
	if r.sender.calls() != 2 {
		t.Errorf("sent %d messages, want one per topic", r.sender.calls())
	}
}

func TestProcess_EmptyCatalogSkipsSlotWithoutRow(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 0, sixHours)
	r.job.process(t.Context(), sixHours)
	if r.sender.calls() != 0 {
		t.Error("nothing to send from an empty catalog")
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 0 {
		t.Errorf("rows = %v, want none", st)
	}
}

func TestProcess_HiddenPokemonAreNeverPicked(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 6, sixHours)
	if _, err := r.db.Write.ExecContext(t.Context(), `UPDATE pokemon SET position = -id WHERE id <> 4`); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		r.clock.Advance(6 * time.Hour)
		r.job.process(t.Context(), sixHours)
	}
	_, ids := r.rows(t, sixHours.Name)
	if len(ids) != 5 {
		t.Fatalf("rows = %v", ids)
	}
	for _, id := range ids {
		if id != 4 {
			t.Fatalf("picked %d, only 4 is visible (fallback allows repeats when the catalog is smaller than 50)", id)
		}
	}
}

func TestProcess_NoRepeatWithinLast50(t *testing.T) {
	five := Topic{Name: "random-pokemon-dev", Interval: 5 * time.Minute}
	r := newRig(t, "2026-12-10T00:00:00Z", 60, five)
	for range 200 {
		r.job.process(t.Context(), five)
		r.clock.Advance(5 * time.Minute)
	}
	_, ids := r.rows(t, five.Name)
	if len(ids) != 200 {
		t.Fatalf("rows = %d", len(ids))
	}
	for i := range ids {
		seen := map[int64]bool{}
		for _, id := range ids[i:min(i+50, len(ids))] {
			if seen[id] {
				t.Fatalf("pokemon %d repeated inside a window of 50 sends starting at %d", id, i)
			}
			seen[id] = true
		}
	}
}

func TestProcess_RecentExclusionIsPerTopic(t *testing.T) {
	other := Topic{Name: "random-pokemon-qa", Interval: 6 * time.Hour}
	r := newRig(t, "2026-12-10T06:00:00Z", 51, sixHours, other)
	// Fill the dev topic with 50 sends of ids 1..50.
	for i := 1; i <= 50; i++ {
		if _, err := r.db.Write.ExecContext(t.Context(),
			`INSERT INTO push_sends (topic, slot_at, pokemon_id, status, created_at, updated_at) VALUES (?, ?, ?, 'sent', 1, 1)`,
			sixHours.Name, utc("2026-12-10T00:00:00Z").Add(-time.Duration(i)*sixHours.Interval).UnixMilli(), i); err != nil {
			t.Fatal(err)
		}
	}
	r.job.process(t.Context(), sixHours)
	if got := r.sender.messages()[0].Data["pokemonId"]; got != "51" {
		t.Errorf("dev topic picked %s, only 51 is outside its last 50", got)
	}
}

func TestSend_PermanentErrorIsNotRetried(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	r.sender.errs = []error{fmt.Errorf("bad topic: %w", ErrPermanent)}
	r.job.process(t.Context(), sixHours)

	if r.sender.calls() != 1 {
		t.Errorf("calls = %d, a 4xx must not be retried", r.sender.calls())
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 1 || st[0] != db.PushFailed {
		t.Errorf("rows = %v, want one failed", st)
	}
	var mid *string
	if err := r.db.Read.QueryRowContext(t.Context(), `SELECT message_id FROM push_sends`).Scan(&mid); err != nil || mid != nil {
		t.Errorf("failed row has message_id %v (%v)", mid, err)
	}
}

func TestSend_TransientErrorIsRetriedWithBackoff(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	r.sender.errs = []error{errors.New("503"), errors.New("timeout")}
	r.job.process(t.Context(), sixHours)

	if r.sender.calls() != 3 || len(r.sender.messages()) != 1 {
		t.Errorf("calls = %d, want 3 (2 failures, 1 success)", r.sender.calls())
	}
	if len(r.waits) != 2 || r.waits[0] != time.Second || r.waits[1] != 2*time.Second {
		t.Errorf("backoff waits = %v, want 1s then 2s", r.waits)
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 1 || st[0] != db.PushSent {
		t.Errorf("rows = %v, want one sent", st)
	}
}

func TestSend_GivesUpAfterThreeRetries(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	e := errors.New("503")
	r.sender.errs = []error{e, e, e, e, e}
	r.job.process(t.Context(), sixHours)

	if r.sender.calls() != 4 {
		t.Errorf("calls = %d, want 1 + 3 retries", r.sender.calls())
	}
	if st, _ := r.rows(t, sixHours.Name); len(st) != 1 || st[0] != db.PushFailed {
		t.Errorf("rows = %v, want one failed", st)
	}
}

func TestSend_RetriesStopAtEndOfSlotWindow(t *testing.T) {
	five := Topic{Name: "random-pokemon-dev", Interval: 5 * time.Minute}
	r := newRig(t, "2026-12-10T10:00:00Z", 3, five)
	r.job.Backoff = 10 * time.Minute // longer than the 5m window
	r.sender.errs = []error{errors.New("503"), errors.New("503")}
	r.job.process(t.Context(), five)

	if r.sender.calls() != 1 {
		t.Errorf("calls = %d, the retry would end after the slot window", r.sender.calls())
	}
	if st, _ := r.rows(t, five.Name); len(st) != 1 || st[0] != db.PushFailed {
		t.Errorf("rows = %v, want one failed", st)
	}
}

func TestProcess_DeletesRowsOlderThan30Days(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	old := utc("2026-12-10T06:00:00Z").Add(-31 * 24 * time.Hour).UnixMilli()
	fresh := utc("2026-12-10T06:00:00Z").Add(-29 * 24 * time.Hour).UnixMilli()
	for _, slot := range []int64{old, fresh} {
		if _, err := r.db.Write.ExecContext(t.Context(),
			`INSERT INTO push_sends (topic, slot_at, pokemon_id, status, created_at, updated_at) VALUES ('t', ?, 1, 'sent', 1, 1)`, slot); err != nil {
			t.Fatal(err)
		}
	}
	r.job.process(t.Context(), sixHours)
	if st, _ := r.rows(t, "t"); len(st) != 1 {
		t.Errorf("rows left = %d, want only the 29-day-old one", len(st))
	}
}

func TestRun_SendsEachSlotAcrossMidnightAndStopsOnCancel(t *testing.T) {
	r := newRig(t, "2026-12-10T17:59:00Z", 20, sixHours)
	ctx, cancel := context.WithCancel(t.Context())
	inner := r.job.Wait
	waits := 0
	r.job.Wait = func(ctx context.Context, d time.Duration) error {
		waits++
		if waits == 4 { // after the 18:00, 00:00 and 06:00 slots were sent
			cancel()
		}
		return inner(ctx, d)
	}
	done := make(chan struct{})
	go func() { defer close(done); r.job.Run(ctx) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop after the context was cancelled")
	}

	var slots []string
	for _, m := range r.sender.messages() {
		slots = append(slots, m.Data["slotAt"])
	}
	want := []string{"2026-12-10T18:00:00Z", "2026-12-11T00:00:00Z", "2026-12-11T06:00:00Z"}
	if fmt.Sprint(slots) != fmt.Sprint(want) {
		t.Errorf("slots = %v, want %v", slots, want)
	}
	if r.waits[0] != time.Minute {
		t.Errorf("first wait = %s, want 1m (17:59 -> 18:00)", r.waits[0])
	}
}

func TestRun_EarlyWakeUpWaitsAgain(t *testing.T) {
	r := newRig(t, "2026-12-10T05:59:00Z", 20, sixHours)
	ctx, cancel := context.WithCancel(t.Context())
	inner := r.job.Wait
	waits := 0
	r.job.Wait = func(ctx context.Context, d time.Duration) error {
		waits++
		switch waits {
		case 1:
			r.clock.Advance(d / 2) // woke up half way
			return nil
		case 3: // after 06:00 was sent
			cancel()
		}
		return inner(ctx, d)
	}
	r.job.Run(ctx)
	if got := len(r.sender.messages()); got != 1 {
		t.Errorf("sent %d messages, want exactly the 06:00 one", got)
	}
}

func TestWait_DefaultTimerHonoursContext(t *testing.T) {
	j := &RandomPokemonJob{}
	if err := j.wait(t.Context(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := j.wait(ctx, time.Hour); err == nil {
		t.Fatal("a cancelled context must end the wait")
	}
}

func pushJobState(t *testing.T, reg *jobstatus.Registry, topic string) jobstatus.Job {
	t.Helper()
	for _, j := range reg.Snapshot() {
		if j.Name == JobName(topic) {
			return j
		}
	}
	t.Fatalf("no job %q in the registry", JobName(topic))
	return jobstatus.Job{}
}

func TestStatus_SentSlotIsReportedWithoutError(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	r.job.Status = jobstatus.NewRegistry(r.clock)
	r.job.process(t.Context(), sixHours)
	if j := pushJobState(t, r.job.Status, sixHours.Name); j.Runs != 1 || j.Running || j.LastError != "" {
		t.Fatalf("job = %+v", j)
	}
}

func TestStatus_FailedSendIsReportedAsError(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 3, sixHours)
	r.job.Status = jobstatus.NewRegistry(r.clock)
	r.sender.errs = []error{fmt.Errorf("bad topic: %w", ErrPermanent)}
	r.job.process(t.Context(), sixHours)
	if j := pushJobState(t, r.job.Status, sixHours.Name); j.Runs != 1 || !strings.Contains(j.LastError, "bad topic") {
		t.Fatalf("job = %+v", j)
	}
}

func TestStatus_EmptyCatalogIsReportedAsError(t *testing.T) {
	r := newRig(t, "2026-12-10T06:00:00Z", 0, sixHours)
	r.job.Status = jobstatus.NewRegistry(r.clock)
	r.job.process(t.Context(), sixHours)
	if j := pushJobState(t, r.job.Status, sixHours.Name); !strings.Contains(j.LastError, "catalog is empty") {
		t.Fatalf("job = %+v", j)
	}
}

func TestStatus_MissedSlotIsNotARunAndNextSlotIsKnown(t *testing.T) {
	r := newRig(t, "2026-12-10T06:15:01Z", 3, sixHours)
	r.job.Status = jobstatus.NewRegistry(r.clock)
	ctx, cancel := context.WithCancel(t.Context())
	r.job.Wait = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
	r.job.Topics = []Topic{sixHours}
	r.job.Run(ctx)
	j := pushJobState(t, r.job.Status, sixHours.Name)
	if j.Runs != 0 {
		t.Fatalf("a missed slot counted as a run: %+v", j)
	}
	if want := utc("2026-12-10T12:00:00Z"); !j.NextRun.Equal(want) {
		t.Fatalf("NextRun = %v, want %v", j.NextRun, want)
	}
}
