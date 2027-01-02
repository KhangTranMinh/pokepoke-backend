package campaign_test

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

// reportData writes entries, messages and goal events by hand, so that every
// number of a report is counted on paper.
type reportData struct {
	e   *env
	id  int64
	seq int
}

func newReportData(t *testing.T, change func(d *campaign.Definition)) *reportData {
	t.Helper()
	e := newEnv(t)
	d := behaviour("cart")
	d.Push, d.Category = true, campaign.CategoryPromotion
	if change != nil {
		change(&d)
	}
	return &reportData{e: e, id: e.start(d)}
}

// entry adds a user (once) and one entry decided ago before now; it returns the
// entry id and the decision time.
func (r *reportData) entry(user, state, reason string, ago time.Duration) (int64, int64) {
	r.e.t.Helper()
	r.seq++
	r.e.exec("INSERT OR IGNORE INTO users (id, email, display_name, created_at) VALUES (?, ?, 'x', 0)", user, user+"@example.com")
	at := r.e.clk.Now().Add(-ago).UnixMilli()
	decided := at
	if state == campaign.StateWaiting {
		decided = 0
	}
	r.e.exec(`INSERT INTO campaign_entries (campaign_id, user_id, occurrence, occurred_at, due_at, state, reason, decided_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.id, user, strconv.Itoa(r.seq), at, at, state, reason, decided, at)
	return int64(r.e.count("SELECT MAX(id) FROM campaign_entries")), at
}

// message adds one row of a channel; set is "column = value, ..." of what
// happened to it.
func (r *reportData) message(entry int64, user, channel, set string) {
	r.e.t.Helper()
	r.seq++
	id := "m" + strconv.Itoa(r.seq)
	state := ""
	if channel == "push" {
		state = "done"
	}
	r.e.exec(`INSERT INTO campaign_messages (id, entry_id, campaign_id, user_id, channel, created_at, expires_at, send_state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, entry, r.id, user, channel, r.seq, r.e.clk.Now().Add(-time.Minute).UnixMilli(), state)
	if set != "" {
		r.e.exec("UPDATE campaign_messages SET "+set+" WHERE id = ?", id)
	}
}

func (r *reportData) goal(user string, at int64) {
	r.e.t.Helper()
	r.seq++
	r.e.exec(`INSERT INTO events (id, user_id, name, source, properties, occurred_at, received_at) VALUES (?, ?, ?, 'server', '{}', ?, ?)`,
		"g"+strconv.Itoa(r.seq), user, events.RewardRedeemed, at, at)
}

func (r *reportData) report() campaign.Report {
	r.e.t.Helper()
	got, err := r.e.svc.Report(r.e.t.Context(), r.id)
	if err != nil {
		r.e.t.Fatal(err)
	}
	return got
}

func TestReport_HandCountedNumbers(t *testing.T) {
	r := newReportData(t, nil)
	const d = 48 * time.Hour
	day := (24 * time.Hour).Milliseconds()
	sent := func(user string, ago time.Duration) (int64, int64) { return r.entry(user, campaign.StateSent, "", ago) }

	// s1: converts, opens both channels. A test message of theirs counts nowhere.
	id, at := sent("s1", d)
	r.goal("s1", at+1000)
	r.message(id, "s1", "inapp", "shown_at = 1, clicked_at = 2")
	r.message(id, "s1", "push", "sent_at = 1, clicked_at = 2")
	test, _ := r.entry("s1", campaign.StateSent, "", time.Hour)
	r.e.exec("UPDATE campaign_entries SET test = 1 WHERE id = ?", test)
	r.message(test, "s1", "push", "test = 1, sent_at = 1, clicked_at = 1")
	// s2: the goal exactly 24 h later still counts.
	id, at = sent("s2", d)
	r.goal("s2", at+day)
	r.message(id, "s2", "inapp", "shown_at = 1")
	r.message(id, "s2", "push", "sent_at = 1")
	// s3: a millisecond too late.
	id, at = sent("s3", d)
	r.goal("s3", at+day+1)
	r.message(id, "s3", "inapp", "")
	r.message(id, "s3", "push", "cancelled_at = 1, cancel_reason = 'quiet_hours'")
	// s4: the goal before the decision is not a conversion.
	id, at = sent("s4", d)
	r.goal("s4", at-1)
	r.message(id, "s4", "inapp", "cancelled_at = 1, cancel_reason = 'goal'")
	r.message(id, "s4", "push", "push_error = 'unknown'")
	// s5: two sends, counted once and from the first decision.
	id, at = sent("s5", d)
	r.message(id, "s5", "push", "cancelled_at = 1, cancel_reason = 'frequency_limit'")
	second, _ := sent("s5", d-time.Hour)
	r.goal("s5", at+day+time.Hour.Milliseconds())
	r.message(second, "s5", "inapp", "dismissed_at = 1")
	r.message(second, "s5", "push", "sent_at = 1")
	// s6: the 24 hours are not over.
	id, at = sent("s6", time.Hour)
	r.goal("s6", at+1)
	r.message(id, "s6", "inapp", "expires_at = 9999999999999")
	r.message(id, "s6", "push", "send_state = 'queued'")
	// old: the events of that day are gone.
	_, at = sent("old", events.Retention+time.Hour)
	r.goal("old", at+1)
	// Control: the goal at the very moment of the decision counts.
	_, at = r.entry("c1", campaign.StateControl, "", d)
	r.goal("c1", at)
	r.entry("c2", campaign.StateControl, "", d)
	r.entry("b1", campaign.StateBlocked, campaign.ReasonPreference, d)
	r.entry("b2", campaign.StateBlocked, campaign.ReasonSuperseded, d)
	r.entry("b2", campaign.StateBlocked, campaign.ReasonGoal, d)
	r.entry("w1", campaign.StateWaiting, "", 0)
	r.entry("w2", campaign.StateBlocked, campaign.ReasonSuperseded, time.Hour)
	r.entry("w2", campaign.StateWaiting, "", 0)
	// A test account and a demo account are in no number.
	for _, u := range []string{"qa", "demo"} {
		id, at := sent(u, d)
		r.goal(u, at+1)
		r.message(id, u, "push", "sent_at = 1, clicked_at = 1")
	}
	r.e.testAccount("qa")
	r.e.exec("UPDATE users SET demo = 1 WHERE id = 'demo'")

	got := r.report()
	got.Campaign = campaign.Campaign{}
	want := campaign.Report{
		Eligible: 13, Waiting: 2, Blocked: 2,
		BlockedBy: []campaign.Count{{Reason: "goal", People: 1}, {Reason: "preference", People: 1}},
		Sent:      campaign.Group{People: 7, Measured: 5, Converted: 2, Open: 1, Expired: 1},
		Control:   campaign.Group{People: 2, Measured: 2, Converted: 1},
		InApp: campaign.Channel{Made: 6, Delivered: 3, Acted: 1, Waiting: 1, ActedMeasured: 1, ActedConverted: 1,
			Lost: []campaign.Count{{Reason: "expired", People: 1}, {Reason: "goal", People: 1}}},
		Push: campaign.Channel{Made: 6, Delivered: 3, Acted: 1, Unknown: 1, Waiting: 1, ActedMeasured: 1, ActedConverted: 1,
			Lost: []campaign.Count{{Reason: "quiet_hours", People: 1}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func TestReport_WindowAndRetentionBoundaries(t *testing.T) {
	r := newReportData(t, nil)
	r.entry("open", campaign.StateSent, "", 24*time.Hour)
	r.entry("done", campaign.StateSent, "", 24*time.Hour+time.Millisecond)
	r.entry("kept", campaign.StateControl, "", events.Retention)
	r.entry("lost", campaign.StateControl, "", events.Retention+time.Millisecond)
	got := r.report()
	if got.Sent != (campaign.Group{People: 2, Measured: 1, Open: 1}) || got.Control != (campaign.Group{People: 2, Measured: 1, Expired: 1}) {
		t.Fatalf("%+v %+v", got.Sent, got.Control)
	}
}

func TestReport_NothingAndNoGoal(t *testing.T) {
	r := newReportData(t, func(d *campaign.Definition) { d.Goal = "" })
	got := r.report()
	if got.Eligible != 0 || got.Sent != (campaign.Group{}) || got.Push.Made != 0 {
		t.Fatalf("%+v", got)
	}
	_, at := r.entry("s1", campaign.StateSent, "", 48*time.Hour)
	r.goal("s1", at+1)
	if got := r.report(); got.Sent.Converted != 0 || got.Sent.Measured != 1 {
		t.Fatalf("%+v", got.Sent)
	}
	if _, err := r.e.svc.Report(t.Context(), 99); !errors.Is(err, campaign.ErrNotFound) {
		t.Fatal(err)
	}
}

// The whole way: the job decides, the app acts, the goal happens.
func TestReport_AfterARealRun(t *testing.T) {
	e := newEnv(t)
	u := e.member("ash")
	d := behaviour("cart")
	d.Push, d.Wait = true, 0
	id := e.start(d)
	s := &fakeSender{}
	e.trigger(u, s)
	e.clk.Advance(time.Hour)
	e.did(u, events.RewardRedeemed)
	e.clk.Advance(24 * time.Hour)
	got, err := e.svc.Report(t.Context(), id)
	if err != nil || got.Sent != (campaign.Group{People: 1, Measured: 1, Converted: 1}) || got.Push.Delivered != 1 || got.InApp.Made != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
