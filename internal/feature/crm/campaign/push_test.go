package campaign_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

func TestPush_BothChannelsAndTheDataOfTheContract(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	d := pushOnly("cart")
	d.InApp, d.ImageURL = true, "https://example.com/a.png"
	id := e.start(d)
	s := &fakeSender{}
	e.trigger(u, s)
	e.push(s)
	if s.count() != 1 || e.pushes(u) != "sent" || len(e.inbox(u)) != 1 {
		t.Fatal(s.count(), e.pushes(u))
	}
	m := s.sent[0]
	if m.Token != "token-inst-"+u || m.Topic != "" || m.TTL != 24*time.Hour || len(m.Data) != 7 || m.Data["type"] != "crm_message" ||
		m.Data["category"] != "promotion" || m.Data["title"] != "Quà vẫn chờ" || m.Data["link"] != "rewards/cart" ||
		m.Data["imageUrl"] != d.ImageURL || m.Data["messageId"] == e.inbox(u)[0].ID || m.Data["body"] == "" {
		t.Fatalf("%+v", m)
	}
	list, err := e.svc.List(t.Context())
	if err != nil || list[0].ID != id || list[0].Numbers != (campaign.Numbers{Sent: 1, Pushed: 1}) {
		t.Fatal(list[0].Numbers, err)
	}
}

func TestPush_DeadTokenIsRemoved(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	s := &fakeSender{next: []error{push.ErrDeadToken}}
	e.trigger(u, s)
	if got := e.pushes(u); got != "cancelled no_device" || e.count("SELECT COUNT(*) FROM device_tokens") != 0 {
		t.Fatal(got)
	}
	// Nowhere to push now: the next one is not even eligible.
	e.trigger(u, s)
	if got := e.entries(u); got != "sent, blocked no_device" || s.count() != 1 {
		t.Fatal(got)
	}
}

func TestPush_TemporaryErrorIsRetriedWithBackoffUntilExpiry(t *testing.T) {
	e := newEnv(t)
	u, v := e.member("ash"), e.member("misty")
	e.start(pushOnly("cart"))
	s := &fakeSender{next: []error{push.ErrNotSent, push.ErrNotSent}}
	e.trigger(u, s)
	e.push(s) // too early
	if s.count() != 1 || e.pushes(u) != "sending temporary" {
		t.Fatal(s.count(), e.pushes(u))
	}
	e.clk.Advance(30 * time.Second)
	e.push(s)
	e.clk.Advance(59 * time.Second)
	e.push(s)
	if s.count() != 2 {
		t.Fatal("no backoff", s.count())
	}
	e.clk.Advance(time.Second)
	e.push(s)
	if s.count() != 3 || e.pushes(u) != "sent" {
		t.Fatal(s.count(), e.pushes(u))
	}
	// Still failing when it expires: dropped, and it does not count.
	s.next = []error{push.ErrNotSent}
	e.trigger(v, s)
	e.clk.Advance(25 * time.Hour)
	e.push(s)
	if got := e.pushes(v); got != "cancelled expired" || e.count("SELECT COUNT(*) FROM campaign_messages WHERE user_id = ? AND counted_at > 0", v) != 0 {
		t.Fatal(got)
	}
}

func TestPush_UnknownResultIsNeverSentAgain(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	s := &fakeSender{next: []error{errors.New("connection reset")}}
	e.trigger(u, s)
	e.clk.Advance(time.Hour)
	e.push(s)
	if s.count() != 1 || e.pushes(u) != "done unknown" {
		t.Fatal(s.count(), e.pushes(u))
	}
}

func TestPush_ConfigurationErrorKeepsTheMessageAndTheToken(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	s := &fakeSender{next: []error{push.ErrPermanent}}
	e.did(u, events.CartAdded)
	e.run()
	for range 2 { // the status stays wrong between the retries
		if err := e.svc.PushOnce(t.Context(), s); err == nil {
			t.Fatal("the job hides it")
		}
	}
	if s.count() != 1 || e.pushes(u) != "sending config" || e.count("SELECT COUNT(*) FROM device_tokens") != 1 {
		t.Fatal(s.count(), e.pushes(u))
	}
	e.clk.Advance(5 * time.Minute)
	e.push(s)
	if e.pushes(u) != "sent" {
		t.Fatal(e.pushes(u))
	}
}

// panicking stands for a server that dies while FCM is being called.
type panicking struct{}

func (panicking) Send(context.Context, push.Message) (string, error) { panic("killed") }

func TestPush_RestartBetweenSendingAndTheAnswerNeverDuplicates(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	e.did(u, events.CartAdded)
	e.run()
	func() {
		defer func() { _ = recover() }()
		_ = e.svc.PushOnce(t.Context(), panicking{})
	}()
	e.restart()
	s := &fakeSender{}
	e.push(s) // still claimed
	e.clk.Advance(5 * time.Minute)
	e.push(s)
	if s.count() != 0 || e.pushes(u) != "done unknown" {
		t.Fatal(s.count(), e.pushes(u))
	}
}

func TestPush_ConcurrentPassesSendOnce(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.phone(u, "tablet")
	e.start(pushOnly("cart"))
	e.did(u, events.CartAdded)
	e.run()
	s := &fakeSender{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.svc.PushOnce(t.Context(), s); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if s.count() != 2 || s.sent[0].Token == s.sent[1].Token || e.pushes(u) != "sent" {
		t.Fatal(s.count(), e.pushes(u))
	}
}

// until moves to the millisecond before the one trigger will send at.
func (e *env) until(t time.Time) { e.clk.Advance(t.Sub(e.clk.Now()) - time.Millisecond) }

func TestPush_TwoADayAtTheExactBoundary(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	s := &fakeSender{}
	e.trigger(u, s)
	first := e.clk.Now()
	e.clk.Advance(time.Hour)
	e.trigger(u, s)
	e.until(first.Add(24*time.Hour - time.Millisecond))
	e.trigger(u, s)
	if s.count() != 2 {
		t.Fatal("third within a day", s.count())
	}
	e.trigger(u, s) // exactly 24 h after the first
	if s.count() != 3 || e.pushes(u) != "sent, sent, cancelled frequency_limit, sent" {
		t.Fatal(s.count(), e.pushes(u))
	}
}

func TestPush_FiveAWeekAtTheExactBoundaryAndServiceIsNotLimited(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	e.start(pushOnly("cart"))
	s := &fakeSender{}
	e.trigger(u, s)
	first := e.clk.Now()
	for _, day := range []int{0, 1, 1, 2} {
		if at := first.Add(time.Duration(day) * 24 * time.Hour); at.After(e.clk.Now()) {
			e.until(at)
		}
		e.trigger(u, s)
	}
	e.until(first.Add(7*24*time.Hour - time.Millisecond))
	e.trigger(u, s)
	if s.count() != 5 {
		t.Fatal("sixth within a week", s.count())
	}
	e.trigger(u, s) // exactly 7 days after the first
	if s.count() != 6 {
		t.Fatal("a week later", s.count(), e.pushes(u))
	}
	d := pushOnly("bill")
	d.Category, d.Trigger = campaign.CategoryService, events.CreditDepleted
	e.start(d)
	for range 3 {
		e.clk.Advance(time.Millisecond)
		e.did(u, events.CreditDepleted)
		e.run()
		e.push(s)
	}
	if s.count() != 9 {
		t.Fatal("service messages are limited", s.count())
	}
	// And they do not use up the promotions' allowance.
	e.clk.Advance(48 * time.Hour)
	e.trigger(u, s)
	if s.count() != 10 {
		t.Fatal(s.count(), e.pushes(u))
	}
}

func TestPush_QuietHours(t *testing.T) {
	for name, c := range map[string]struct {
		hour, minute int
		sends        bool
	}{"21:59": {21, 59, true}, "22:00": {22, 0, false}, "07:59": {7, 59, false}, "08:00": {8, 0, true}, "00:30": {0, 30, false}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			u := e.member("ash")
			e.testAccount(e.member("qa"))
			d := pushOnly("cart")
			d.InApp = true
			d.Category = campaign.CategoryService // quiet hours apply to every push
			e.start(d)
			e.at(c.hour, c.minute)
			s := &fakeSender{}
			e.trigger(u, s)
			if (s.count() == 1) != c.sends || len(e.inbox(u)) != 1 {
				t.Fatal(s.count(), e.pushes(u))
			}
			if c.sends {
				return
			}
			e.at(8, 0)
			e.push(s)
			if s.count() != 1 {
				t.Fatal("not sent at 08:00", e.pushes(u))
			}
		})
	}
}

func TestPush_QuietHoursDropWhatWouldExpireAndTestAccountsSkipThem(t *testing.T) {
	e := newEnv(t)
	u, qa := e.member("ash"), e.member("qa")
	e.testAccount(qa)
	d := pushOnly("cart")
	d.Expiry = 9 * time.Hour // 23:00 + 9 h is exactly 08:00
	e.start(d)
	e.at(23, 0)
	s := &fakeSender{}
	for _, id := range []string{u, qa} {
		e.did(id, events.CartAdded)
	}
	e.run()
	e.push(s)
	if got := e.pushes(u); got != "cancelled quiet_hours" || s.count() != 1 || e.pushes(qa) != "sent" {
		t.Fatal(got, e.pushes(qa))
	}
}

func TestPush_CheckedAgainRightBeforeSending(t *testing.T) {
	for name, c := range map[string]struct {
		change func(e *env, id int64, u string)
		want   string
	}{
		"goal":              {func(e *env, _ int64, u string) { e.did(u, events.RewardRedeemed) }, "cancelled goal"},
		"preference":        {func(e *env, _ int64, u string) { _ = e.svc.SetPromotions(t.Context(), u, false) }, "cancelled preference"},
		"stop":              {func(e *env, _ int64, _ string) { e.stop(true); e.stop(false) }, "cancelled stopped"},
		"end":               {func(e *env, id int64, _ string) { e.status(id, campaign.ActionEnd) }, "cancelled ended"},
		"expiry":            {func(e *env, _ int64, _ string) { e.clk.Advance(25 * time.Hour) }, "cancelled expired"},
		"pause":             {func(e *env, id int64, _ string) { e.status(id, campaign.ActionPause) }, "queued"},
		"notifications off": {func(e *env, _ int64, _ string) { e.exec("UPDATE client_installations SET push_enabled = 0") }, "cancelled no_device"},
		"ios":               {func(e *env, _ int64, _ string) { e.exec("UPDATE client_installations SET platform = 'ios'") }, "cancelled no_device"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			u := e.member("ash")
			d := pushOnly("cart")
			d.Goal = events.RewardRedeemed
			id := e.start(d)
			e.did(u, events.CartAdded)
			e.run()
			c.change(e, id, u)
			s := &fakeSender{}
			e.push(s)
			if got := e.pushes(u); got != c.want || s.count() != 0 {
				t.Fatal(got, s.count())
			}
			if name == "pause" {
				e.status(id, campaign.ActionStart)
				e.clk.Advance(time.Minute)
				e.push(s)
				if s.count() != 1 {
					t.Fatal("not sent after resume")
				}
			}
		})
	}
}

func TestPush_OneChannelReachingTheUserDropsTheOther(t *testing.T) {
	e := newEnv(t)
	u, v := e.member("ash"), e.member("misty")
	d := pushOnly("cart")
	d.InApp = true
	e.start(d)
	s := &fakeSender{}
	// Seen in the app first: not pushed.
	e.did(u, events.CartAdded)
	e.run()
	if err := e.svc.RecordAction(t.Context(), u, e.inbox(u)[0].ID, campaign.Shown, httpx.Client{}); err != nil {
		t.Fatal(err)
	}
	e.push(s)
	if got := e.pushes(u); got != "cancelled seen_inapp" || s.count() != 0 {
		t.Fatal(got)
	}
	// Opened from the push: the in-app one is not shown.
	e.trigger(v, s)
	id := s.sent[0].Data["messageId"]
	open := func(user, sent string) {
		_, err := e.events.Ingest(t.Context(), user, "inst-"+user, []events.Incoming{{ID: sent, SentID: sent, Name: events.PushOpened,
			SessionID: "s" + user, Seq: 1, OccurredAt: e.clk.Now(), Properties: []byte(`{"messageId":"` + id + `"}`)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	open(u, "e1") // somebody else's id
	if len(e.inbox(v)) != 1 || e.count("SELECT COUNT(*) FROM campaign_messages WHERE id = ? AND clicked_at > 0", id) != 0 {
		t.Fatal("another user changed it")
	}
	open(v, "e2")
	open(v, "e3")
	if len(e.inbox(v)) != 0 || e.svc.Pending(v) || e.count("SELECT COUNT(*) FROM campaign_messages WHERE id = ? AND clicked_at > 0", id) != 1 {
		t.Fatal("not marked as opened")
	}
	list, err := e.svc.List(t.Context())
	if err != nil || list[0].Numbers.Pushed != 1 || list[0].Numbers.Opened != 1 || list[0].Numbers.Dropped != 1 || list[0].Numbers.Clicked != 0 {
		t.Fatal(list[0].Numbers, err)
	}
}

func TestPush_SendTestPerChannel(t *testing.T) {
	e := newEnv(t)
	u := e.member("qa")
	e.testAccount(u)
	e.testAccount(e.user("bare", "vi"))
	d := pushOnly("cart")
	d.InApp = true
	id, err := e.svc.Save(t.Context(), campaign.Change{Definition: d})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SendTest(t.Context(), id, "bare", false, true); !errors.Is(err, campaign.ErrNoDevice) {
		t.Fatal(err)
	}
	if err := e.svc.SendTest(t.Context(), id, u, false, false); !errors.Is(err, campaign.ErrChannel) {
		t.Fatal(err)
	}
	e.at(23, 0)
	if err := e.svc.SendTest(t.Context(), id, u, false, true); err != nil {
		t.Fatal(err)
	}
	s := &fakeSender{}
	e.push(s)
	if s.count() != 1 || len(e.inbox(u)) != 0 {
		t.Fatal(s.count())
	}
	devices, accounts, err := e.svc.Devices(t.Context())
	if err != nil || devices != 1 || accounts != 1 {
		t.Fatal(devices, accounts, err)
	}
}
