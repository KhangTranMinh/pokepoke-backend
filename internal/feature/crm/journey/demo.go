package journey

// Dữ liệu giả cho local / dev (idea-crm.md, "Dữ liệu giả ở dev"). Cố định theo số user và ngày: cùng đầu vào
// cho cùng nội dung. User giả: cờ demo, email *.invalid, không có cách đăng nhập (trigger ở migration 018),
// không có push token, push luôn tắt. Trang này chỉ được đăng ký khi ENV là local / dev (internal/admin).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Sizes of the demo data: the only numbers of accounts that can be made.
var demoSizes = []int{100, 300, 1000}

// DemoSizes lists how many demo accounts can be made.
func DemoSizes() []int { return append([]int(nil), demoSizes...) }

const (
	// demoTxEvents: one write transaction holds about this many events, so that
	// other writers get the connection in between.
	demoTxEvents     = 1000
	demoDeleteRows   = 2000
	demoSeed         = 39
	demoDays         = 30
	demoVisitorEvery = 8 // one visitor who never signs in per this many accounts
)

// Errors of the demo data.
var (
	ErrDemoExists = errors.New("journey: demo data already exists")
	ErrDemoBusy   = errors.New("journey: demo data is being written")
	ErrDemoSize   = errors.New("journey: unknown demo size")
)

// DemoData is how much demo data exists.
type DemoData struct{ Users, Events int64 }

// DemoCounts counts the demo data.
func (s *Service) DemoCounts(ctx context.Context) (DemoData, error) {
	u, e, err := s.store.DemoCounts(ctx)
	return DemoData{Users: u, Events: e}, err
}

// GenerateDemo makes users demo accounts (one of DemoSizes) with their events of
// the last 30 days. It refuses while demo data exists.
func (s *Service) GenerateDemo(ctx context.Context, users int) (DemoData, error) {
	var out DemoData
	valid := false
	for _, n := range demoSizes {
		valid = valid || n == users
	}
	if !valid {
		return out, ErrDemoSize
	}
	if !s.demo.TryLock() {
		return out, ErrDemoBusy
	}
	defer s.demo.Unlock()
	have, err := s.DemoCounts(ctx)
	if err != nil {
		return out, err
	}
	if have.Users > 0 || have.Events > 0 {
		return have, ErrDemoExists
	}
	defer s.forget()

	g := newGenerator(s.clk.Now())
	var batch []db.DemoUser
	held := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := s.store.InTx(ctx, func(tx *sql.Tx) error {
			for _, u := range batch {
				if err := db.InsertDemoUserTx(ctx, tx, u); err != nil {
					return err
				}
			}
			return nil
		})
		batch, held = batch[:0], 0
		return err
	}
	for i := 1; i <= users+users/demoVisitorEvery; i++ {
		var u db.DemoUser
		if i <= users {
			u = g.account(i)
			out.Users++
		} else {
			u = g.visitor()
		}
		out.Events += int64(len(u.Events))
		batch = append(batch, u)
		if held += len(u.Events); held >= demoTxEvents {
			if err := flush(); err != nil {
				return out, fmt.Errorf("write demo data: %w", err)
			}
		}
	}
	if err := flush(); err != nil {
		return out, fmt.Errorf("write demo data: %w", err)
	}
	return out, nil
}

// RemoveDemo deletes every demo account, installation and event, in batches.
func (s *Service) RemoveDemo(ctx context.Context) error {
	if !s.demo.TryLock() {
		return ErrDemoBusy
	}
	defer s.demo.Unlock()
	defer s.forget()
	for {
		n, err := s.store.DeleteDemoBatch(ctx, demoDeleteRows)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
}

// generator makes the demo rows from a fixed seed.
type generator struct {
	r    *rand.Rand
	ids  *rand.ChaCha8
	now  time.Time // the newest moment of the data
	user *db.DemoUser
	// of the visit being written
	install, session, userID string
	seq                      int64
	at                       time.Time
}

func newGenerator(now time.Time) *generator {
	return &generator{
		r:   rand.New(rand.NewPCG(demoSeed, demoSeed)), //nolint:gosec // demo data wants the same numbers each time
		ids: rand.NewChaCha8([32]byte{demoSeed}),
		now: now.Truncate(time.Hour),
	}
}

func (g *generator) id() string {
	id, err := uuid.NewRandomFromReader(g.ids)
	if err != nil {
		panic("journey: a ChaCha8 reader does not fail: " + err.Error())
	}
	return id.String()
}

func (g *generator) chance(percent int) bool { return g.r.IntN(100) < percent }

func (g *generator) pick(values ...string) string { return values[g.r.IntN(len(values))] }

// installation adds a device to the user being made.
func (g *generator) installation(first time.Time) string {
	i := db.DemoInstallation{ID: g.id(), Platform: "android", AppVersion: g.pick("1.4.0", "1.5.0", "1.5.0"),
		OSVersion: g.pick("14", "15", "16"), DeviceModel: g.pick("Pixel 8", "Pixel 9", "SM-A556E"),
		Locale: g.pick("vi", "vi", "vi", "en"), FirstSeenAt: first.UnixMilli(), LastSeenAt: first.UnixMilli()}
	if g.chance(35) {
		i.Platform, i.OSVersion, i.DeviceModel = "ios", g.pick("18.5", "26.0"), g.pick("iPhone 15", "iPhone 17")
	}
	i.BuildNumber = 40
	g.user.Installations = append(g.user.Installations, i)
	return i.ID
}

// add appends one event a little after the previous one.
func (g *generator) add(source, name string, props map[string]any) {
	g.at = g.at.Add(time.Duration(2+g.r.IntN(40)) * time.Second)
	if g.at.After(g.now) {
		return
	}
	if props == nil {
		props = map[string]any{}
	}
	b, _ := json.Marshal(props) // strings and numbers always marshal
	e := db.Event{ID: g.id(), UserID: g.userID, InstallationID: g.install, SessionID: g.session, Name: name,
		Source: source, Properties: string(b), OccurredAt: g.at.UnixMilli(), ReceivedAt: g.at.UnixMilli()}
	if source == events.SourceClient {
		g.seq++
		e.Seq = g.seq
	}
	g.user.Events = append(g.user.Events, e)
	i := &g.user.Installations[len(g.user.Installations)-1]
	i.LastSeenAt = max(i.LastSeenAt, e.OccurredAt)
}

func (g *generator) client(name string, props map[string]any) {
	g.add(events.SourceClient, name, props)
}
func (g *generator) server(name string, props map[string]any) {
	g.add(events.SourceServer, name, props)
}
func (g *generator) screen(name string) {
	g.client(events.ScreenViewed, map[string]any{"screen": name})
}

func (g *generator) start(at time.Time) {
	g.session, g.seq, g.at = g.id(), 0, at
	g.client(events.AppOpened, nil)
}

func (g *generator) account(n int) db.DemoUser {
	created := g.now.Add(-time.Duration(g.r.IntN(demoDays*24*60-60)+60) * time.Minute)
	u := db.DemoUser{ID: g.id(), Email: fmt.Sprintf("demo-%04d@demo.invalid", n), DisplayName: fmt.Sprintf("Demo user %04d", n),
		CreatedAt: created.UnixMilli()}
	g.user = &u
	g.install, g.userID = g.installation(created), u.ID

	// The first visit: onboarding, sign in (attributed to the account, as the server does).
	g.start(created.Add(-2 * time.Minute))
	g.screen("onboarding")
	g.screen("login")
	g.server(events.UserRegistered, nil)
	g.server(events.LoggedIn, nil)
	g.browse()
	visits := g.r.IntN(12)
	for range visits {
		at := created.Add(time.Duration(g.r.Int64N(int64(g.now.Sub(created)) + 1)))
		g.start(at)
		g.browse()
	}
	balance := int64(10)
	u.Credit = append(u.Credit, db.DemoCredit{Amount: balance, Reason: "welcome", CreatedAt: u.CreatedAt})
	if more := int64(g.r.IntN(60)) - balance; more != 0 {
		u.Credit = append(u.Credit, db.DemoCredit{Amount: more, Reason: "admin", CreatedAt: u.CreatedAt})
	}
	return u
}

// visitor opens the app and leaves before signing in.
func (g *generator) visitor() db.DemoUser {
	at := g.now.Add(-time.Duration(g.r.IntN(demoDays*24*60-60)+60) * time.Minute)
	var u db.DemoUser
	g.user = &u
	g.install, g.userID = g.installation(at), ""
	g.start(at)
	g.screen("onboarding")
	if g.chance(50) {
		g.screen("login")
	}
	return u
}

// browse is what a signed-in visit does after it opened.
func (g *generator) browse() {
	g.screen("home")
	for range 1 + g.r.IntN(4) {
		switch g.r.IntN(7) {
		case 0, 1:
			g.screen("details")
			if g.chance(30) {
				g.screen("favourite")
			}
			g.screen("home")
		case 2:
			g.screen("explore")
			g.screen("quiz")
			for range 1 + g.r.IntN(4) {
				g.server(events.QuizAnswered, map[string]any{"result": g.pick("correct", "wrong"), "credit": 10})
			}
		case 3:
			g.screen("chatbot")
			if g.chance(70) {
				g.server(events.ChatbotAsked, map[string]any{"intent": g.pick("pokemon_info", "compare", "greeting")})
				if g.chance(10) {
					g.server(events.CreditDepleted, nil)
				}
			}
		case 4:
			g.shop()
		case 5:
			if g.chance(50) {
				g.plan()
			}
		default:
			g.screen("me")
			if g.chance(30) {
				g.screen("credit_history")
			}
		}
	}
}

// shop is the redeem funnel with people leaving at every step.
func (g *generator) shop() {
	g.screen("rewards")
	if !g.chance(55) {
		return
	}
	item := map[string]any{"rewardId": 1 + g.r.IntN(20), "price": 10 * (1 + g.r.IntN(10))}
	g.server(events.CartAdded, item)
	if !g.chance(70) {
		return
	}
	g.screen("cart")
	if g.chance(60) {
		g.server(events.RewardRedeemed, item)
		g.screen("collection")
	}
}

// plan is the buy funnel: no payment exists, only its events.
func (g *generator) plan() {
	g.screen("me")
	g.screen("subscription")
	if !g.chance(40) {
		return
	}
	product := g.pick(payment.PlanMonthly, payment.PlanYearly)
	props := map[string]any{"kind": payment.KindSubscriptionPurchase, "productId": product}
	g.server(events.PaymentCreated, props)
	switch {
	case g.chance(60):
		g.server(events.PaymentSucceeded, props)
		g.server(events.SubscriptionStarted, map[string]any{"planId": product})
	case g.chance(50):
		g.server(events.PaymentFailed, map[string]any{"kind": payment.KindSubscriptionPurchase, "productId": product, "failureCode": payment.FailureCardDeclined})
	}
}
