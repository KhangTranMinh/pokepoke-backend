package campaign_test

import (
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

func TestBehaviour_SendsAfterTheWaitAndOnlyOnce(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.did("ash", events.CartAdded) // before the start: not for this campaign
	e.clk.Advance(time.Minute)
	e.start(behaviour("cart"))
	e.did("ash", events.CartAdded)
	e.run()
	if got := e.entries("ash"); got != "waiting" || len(e.inbox("ash")) != 0 {
		t.Fatal(got)
	}
	e.clk.Advance(30 * time.Minute)
	e.run()
	e.run()
	e.restart()
	e.run()
	if got := e.entries("ash"); got != "sent" {
		t.Fatal(got)
	}
	m := e.inbox("ash")
	if len(m) != 1 || m[0].Body != "Chào Ash ash, còn vài credit" || *m[0].Link != "rewards/cart" || m[0].ImageURL != nil ||
		m[0].ExpiresAt != "2027-01-06T03:31:00Z" {
		t.Fatalf("%+v", m)
	}
}

func TestBehaviour_GoalReachedIsNotSentAndNotDelivered(t *testing.T) {
	e := newEnv(t)
	e.user("early", "vi")
	e.user("late", "vi")
	e.start(behaviour("cart"))
	e.did("early", events.CartAdded)
	e.did("late", events.CartAdded)
	e.clk.Advance(time.Minute)
	e.did("early", events.RewardRedeemed)
	e.clk.Advance(30 * time.Minute)
	e.run()
	if a, b := e.entries("early"), e.entries("late"); a != "blocked goal" || b != "sent" {
		t.Fatal(a, "|", b)
	}
	// Reached after the message was made: it is cancelled instead of delivered.
	e.did("late", events.RewardRedeemed)
	if m := e.inbox("late"); len(m) != 0 || e.count("SELECT COUNT(*) FROM campaign_messages WHERE cancel_reason = 'goal'") != 1 {
		t.Fatal(m)
	}
	if e.svc.Pending("late") {
		t.Fatal("still pending")
	}
}

func TestBehaviour_RepeatedTriggerRestartsTheWaitAndOneMessageWaits(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.start(behaviour("cart"))
	e.did("ash", events.CartAdded)
	e.clk.Advance(10 * time.Minute)
	e.did("ash", events.CartAdded)
	e.clk.Advance(20 * time.Minute)
	e.run()
	if got := e.entries("ash"); got != "blocked superseded, waiting" && got != "waiting, blocked superseded" {
		t.Fatal(got)
	}
	e.clk.Advance(10 * time.Minute)
	e.run()
	e.did("ash", events.CartAdded) // the first message still waits
	e.clk.Advance(30 * time.Minute)
	e.run()
	if got := e.entries("ash"); got != "blocked superseded, sent, blocked already_waiting" {
		t.Fatal(got)
	}
}

func TestBehaviour_LateEventIsDueFromWhenItHappened(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.user("old", "vi")
	d := behaviour("cart")
	d.Expiry = 2 * time.Hour
	e.start(d)
	e.clk.Advance(3 * time.Hour)
	e.run() // the cursor is past the moment the events happened
	ingest := func(user, id string, ago time.Duration) {
		_, err := e.events.Ingest(t.Context(), user, "inst-"+user, []events.Incoming{{ID: id, SentID: id, Name: events.ScreenViewed, SessionID: "s" + user,
			Seq: 1, OccurredAt: e.clk.Now().Add(-ago), Properties: []byte(`{"screen":"cart"}`)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	d.Name, d.Trigger = "screen", "screen:cart"
	e.status(1, campaign.ActionEnd)
	e.start(d)
	e.clk.Advance(3 * time.Hour)
	ingest("ash", "e1", 40*time.Minute) // arrives late, already due
	ingest("old", "e2", 150*time.Minute+time.Minute)
	e.run()
	if a, b := e.entries("ash"), e.entries("old"); a != "sent" || b != "blocked expired" {
		t.Fatal(a, "|", b)
	}
}

func TestRunOnce_ConcurrentRunsAndRestartBetweenStepsNeverDuplicate(t *testing.T) {
	e := newEnv(t)
	ids := users(e, 260) // more than one page of members
	seg := e.everyone()
	d := behaviour("once")
	d.Kind, d.Trigger, d.Wait, d.SegmentID, d.Goal = campaign.KindOnce, "", 0, seg, ""
	id := e.start(d)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.svc.RunOnce(t.Context()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	e.restart()
	e.run()
	if n, m := e.count("SELECT COUNT(*) FROM campaign_entries WHERE campaign_id = ? AND state = 'sent'", id), e.count("SELECT COUNT(*) FROM campaign_messages"); n != len(ids) || m != len(ids) {
		t.Fatal(n, m)
	}
	// The database itself refuses a second entry of the same occurrence.
	_, err := e.db.Write.ExecContext(t.Context(), `INSERT INTO campaign_entries (campaign_id, user_id, occurrence, occurred_at, due_at, state, created_at)
		VALUES (?, ?, 'once', 0, 0, 'waiting', 0)`, id, ids[0])
	if err == nil {
		t.Fatal("duplicate entry accepted")
	}
	// Over and nothing waiting: the one-off ends by itself.
	e.clk.Advance(25 * time.Hour)
	e.run()
	if c, _ := e.svc.Get(t.Context(), id); c.Status != campaign.StatusEnded {
		t.Fatal(c.Status)
	}
}

func TestOnce_RestartAfterAnEntryWasMadeButNotDecided(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.start(behaviour("cart"))
	e.did("ash", events.CartAdded)
	e.run() // entered, not due
	e.restart()
	e.clk.Advance(31 * time.Minute)
	e.run()
	if got := e.entries("ash"); got != "sent" {
		t.Fatal(got)
	}
}

func TestPauseHoldsAndResumeGoesOn(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.user("new", "vi")
	id := e.start(behaviour("cart"))
	e.did("ash", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	e.status(id, campaign.ActionPause)
	e.did("new", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	if len(e.inbox("ash")) != 0 || e.svc.Pending("ash") || e.entries("new") != "" {
		t.Fatal("paused campaign still works")
	}
	e.status(id, campaign.ActionStart)
	e.run()
	if len(e.inbox("ash")) != 1 || e.entries("new") != "sent" {
		t.Fatal(e.entries("new"))
	}
	e.status(id, campaign.ActionEnd)
	if len(e.inbox("ash")) != 0 || e.count("SELECT COUNT(*) FROM campaign_messages WHERE cancel_reason = 'ended'") != 2 {
		t.Fatal("ended campaign delivers")
	}
}

func TestExpiry(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.user("down", "vi")
	d := behaviour("cart")
	d.Expiry = time.Hour
	e.start(d)
	e.did("ash", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	e.did("down", events.CartAdded)
	e.clk.Advance(2 * time.Hour) // the server was down
	if len(e.inbox("ash")) != 0 || e.svc.Pending("ash") {
		t.Fatal("expired message delivered")
	}
	e.run()
	if got := e.entries("down"); got != "blocked expired" {
		t.Fatal(got)
	}
}

func TestControlGroup(t *testing.T) {
	e := newEnv(t)
	ids := users(e, 120)
	d := behaviour("promo")
	d.Category = campaign.CategoryPromotion
	id := e.start(d)
	var held string
	for _, u := range ids {
		first := campaign.InControl(id, u)
		if campaign.InControl(id, u) != first {
			t.Fatal("not stable")
		}
		if campaign.InControl(id, u) {
			held = u
		}
	}
	if held == "" {
		t.Fatal("nobody held back in 120")
	}
	e.testAccount(held)
	var other string
	for _, u := range ids {
		if u != held && campaign.InControl(id, u) {
			other = u
		}
	}
	for _, u := range ids {
		e.did(u, events.CartAdded)
	}
	e.clk.Advance(31 * time.Minute)
	e.run()
	control := 0
	for _, u := range ids {
		want := "sent"
		if campaign.InControl(id, u) && u != held {
			want, control = "control", control+1
		}
		if got := e.entries(u); got != want {
			t.Fatal(u, got, want)
		}
	}
	if control == 0 || len(e.inbox(other)) != 0 {
		t.Fatal("the control group got a message")
	}
}

func TestPreferenceOff(t *testing.T) {
	e := newEnv(t)
	e.testAccount(e.user("ash", "vi")) // never in the control group
	e.testAccount(e.user("was", "vi"))
	d := behaviour("promo")
	d.Category, d.Wait = campaign.CategoryPromotion, time.Minute
	e.start(d)
	e.start(behaviour("service"))
	e.did("was", events.CartAdded)
	e.clk.Advance(time.Minute)
	e.run()
	if !e.svc.Pending("was") {
		t.Fatal("nothing pending")
	}
	for _, u := range []string{"ash", "was"} {
		if err := e.svc.SetPromotions(t.Context(), u, false); err != nil {
			t.Fatal(err)
		}
	}
	if m := e.inbox("was"); len(m) != 1 || m[0].Category != campaign.CategoryService {
		t.Fatal("a waiting promotion is delivered", m)
	}
	e.did("ash", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	if got := e.entries("ash"); got != "blocked preference, sent" && got != "sent, blocked preference" {
		t.Fatal(got)
	}
	if m := e.inbox("ash"); len(m) != 1 || m[0].Category != campaign.CategoryService {
		t.Fatal(m)
	}
}

func TestEmergencyStop(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.user("new", "vi")
	e.start(behaviour("cart"))
	e.did("ash", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	e.stop(true)
	e.did("new", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	if len(e.inbox("ash")) != 0 || e.svc.Pending("ash") || pendingHeader(e.call("ash", "GET", "/v1/me/anything", "")) != "" {
		t.Fatal("delivered while stopped")
	}
	if e.entries("new") != "" {
		t.Fatal("decided while stopped")
	}
	e.restart()
	e.stop(false)
	e.run()
	if len(e.inbox("ash")) != 0 || e.entries("new") != "sent" {
		t.Fatal("cancelled message came back, or nothing resumed: " + e.entries("new"))
	}
}

func TestTestAccount_WaitsSixtyTimesShorter(t *testing.T) {
	e := newEnv(t)
	e.testAccount(e.user("qa", "vi"))
	e.user("ash", "vi")
	e.start(behaviour("cart"))
	e.did("qa", events.CartAdded)
	e.did("ash", events.CartAdded)
	e.clk.Advance(30 * time.Second)
	e.run()
	if a, b := e.entries("qa"), e.entries("ash"); a != "sent" || b != "waiting" {
		t.Fatal(a, "|", b)
	}
}

func TestSegment_UnreadableSendsNothingAndUsedOneCanNotBeDeleted(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	seg := e.everyone()
	d := behaviour("cart")
	d.SegmentID = seg
	id := e.start(d)
	once := behaviour("once")
	once.Kind, once.Trigger, once.Wait, once.SegmentID, once.Goal = campaign.KindOnce, "", 0, seg, ""
	other := e.start(once)
	if err := e.segments.Delete(t.Context(), seg, 1, "admin", "r"); err == nil {
		t.Fatal("deleted a segment in use")
	}
	e.exec("UPDATE segments SET definition = '{' WHERE id = ?", seg)
	e.did("ash", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	if err := e.svc.RunOnce(t.Context()); err == nil {
		t.Fatal("no error")
	}
	if got := e.entries("ash"); got != "waiting" || len(e.inbox("ash")) != 0 {
		t.Fatal(got)
	}
	e.status(id, campaign.ActionEnd)
	e.status(other, campaign.ActionEnd)
	if err := e.segments.Delete(t.Context(), seg, 1, "admin", "r"); err != nil {
		t.Fatal(err)
	}
}

func TestSegment_LeftBeforeItWasDue(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	d := behaviour("cart")
	d.SegmentID = e.everyone()
	e.start(d)
	e.did("ash", events.CartAdded)
	e.exec("UPDATE client_installations SET platform = 'ios'")
	e.clk.Advance(31 * time.Minute)
	e.run()
	if got := e.entries("ash"); got != "blocked segment" {
		t.Fatal(got)
	}
}

func TestDeletedAndDemoAccounts(t *testing.T) {
	e := newEnv(t)
	e.user("gone", "vi")
	e.user("demo", "vi")
	e.exec("UPDATE users SET demo = 1 WHERE id = 'demo'")
	e.start(behaviour("cart"))
	e.did("gone", events.CartAdded)
	e.did("demo", events.CartAdded)
	e.clk.Advance(31 * time.Minute)
	e.run()
	if e.entries("demo") != "" || e.entries("gone") != "sent" {
		t.Fatal(e.entries("demo"), e.entries("gone"))
	}
	if err := e.svc.SetPromotions(t.Context(), "gone", false); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.db.DeleteUser(t.Context(), "gone"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if n := e.count("SELECT (SELECT COUNT(*) FROM campaign_entries) + (SELECT COUNT(*) FROM campaign_messages) + (SELECT COUNT(*) FROM message_preferences)"); n != 0 {
		t.Fatal("rows left", n)
	}
	e.run()
	if e.svc.Pending("gone") {
		t.Fatal("pending for a deleted account")
	}
}
