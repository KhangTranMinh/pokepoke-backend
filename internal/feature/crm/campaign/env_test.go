package campaign_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeAuth takes the user id as the token.
type fakeAuth struct{}

func (fakeAuth) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if id, ok := strings.CutPrefix(token, "t-"); ok {
		return auth.Principal{UserID: id}, nil
	}
	return auth.Principal{}, auth.ErrUnauthorized
}

type env struct {
	t        *testing.T
	db       *db.DB
	clk      *fakeClock
	log      *slog.Logger
	events   *events.Service
	segments *segment.Service
	flags    *flags.Service
	svc      *campaign.Service
	h        http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC)}
	e := &env{t: t, db: d, clk: clk, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.flags, err = flags.NewService(t.Context(), d, clk, e.log)
	if err != nil {
		t.Fatal(err)
	}
	e.setFlag(true)
	e.restart()
	return e
}

// restart builds the services again over the same database, as a new process.
func (e *env) restart() {
	e.t.Helper()
	e.events = events.NewService(e.db, e.clk)
	e.segments = segment.NewService(e.db, e.clk, segment.WithUsage(campaign.SegmentUsage))
	svc, err := campaign.NewService(e.t.Context(), e.db, e.segments, e.events, e.clk, e.log)
	if err != nil {
		e.t.Fatal(err)
	}
	e.svc = svc
	e.events.Listen(svc.OnEvent)
	e.events.OnPushOpened(svc.PushOpened)
	// POST /do/{event} is a stand-in for any action that records an event.
	action := func(mux *http.ServeMux) {
		mux.HandleFunc("POST /do/{event}", auth.Require(fakeAuth{}, e.log, func(w http.ResponseWriter, r *http.Request) {
			p, _ := auth.PrincipalFrom(r.Context())
			if err := e.record(r.Context(), p.UserID, r.PathValue("event"), nil); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		mux.HandleFunc("GET /v1/me/anything", auth.Require(fakeAuth{}, e.log, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("{}"))
		}))
	}
	e.h = server.NewHandlerWith(e.log, e.db, []func(http.Handler) http.Handler{svc.Middleware(e.flags)},
		campaign.NewHandler(svc, fakeAuth{}, e.flags, e.log).Register, action)
}

func (e *env) setFlag(on bool) {
	e.t.Helper()
	_, err := e.flags.Save(e.t.Context(), flags.InAppMessage, flags.Settings{Enabled: on, Android: true, IOS: true,
		MinAndroid: "0.0.0", MinIOS: "0.0.0", Percent: 100}, "admin", "r")
	if err != nil {
		e.t.Fatal(err)
	}
}

// user creates an account with an Android device in English or Vietnamese.
func (e *env) user(id, locale string) string {
	e.t.Helper()
	if err := e.db.CreateUser(e.t.Context(), db.NewUser{ID: id, Email: id + "@example.com", DisplayName: "Ash " + id, CreatedAt: e.clk.Now().UnixMilli()}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.UpsertInstallation(e.t.Context(), db.Installation{ID: "inst-" + id, Platform: "android", Flavor: "dev", AppVersion: "1.0.0",
		BuildNumber: 1, OSVersion: "15", DeviceModel: "Pixel", Locale: locale, PushEnabled: true, UserID: id}, e.clk.Now().UnixMilli()); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Write.ExecContext(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) testAccount(id string) {
	e.exec("INSERT INTO test_accounts (user_id, marked_by, created_at) VALUES (?, 'admin', 0)", id)
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.Read.QueryRowContext(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// entry is "state reason" of every entry of a user, oldest first.
func (e *env) entries(userID string) string {
	e.t.Helper()
	rows, err := e.db.Read.QueryContext(e.t.Context(), "SELECT state, reason FROM campaign_entries WHERE user_id = ? ORDER BY id", userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var state, reason string
		if err := rows.Scan(&state, &reason); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(state+" "+reason))
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(out, ", ")
}

func (e *env) record(ctx context.Context, userID, name string, props map[string]any) error {
	return e.db.InTx(ctx, func(tx *sql.Tx) error {
		return e.events.Record(ctx, tx, events.Event{Name: name, UserID: userID, Properties: props})
	})
}

func (e *env) did(userID, name string) {
	e.t.Helper()
	if err := e.record(e.t.Context(), userID, name, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run() {
	e.t.Helper()
	if err := e.svc.RunOnce(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// behaviour is "cart_added, wait 30 minutes, unless reward_redeemed", a service
// message so that no one is held back.
func behaviour(name string) campaign.Definition {
	return campaign.Definition{Name: name, Kind: campaign.KindBehaviour, Trigger: events.CartAdded, Wait: 30 * time.Minute,
		Goal: events.RewardRedeemed, Category: campaign.CategoryService, Template: campaign.TemplatePopup, InApp: true,
		Link: "rewards/cart", Expiry: campaign.DefaultExpiry,
		Content: campaign.Content{VI: campaign.Text{Title: "Quà vẫn chờ", Body: "Chào {ten}, còn {so_credit} credit", Button: "Xem",
			Fallbacks: map[string]string{campaign.VarName: "bạn", campaign.VarCredit: "vài"}}}}
}

func (e *env) start(d campaign.Definition) int64 {
	e.t.Helper()
	id, err := e.svc.Save(e.t.Context(), campaign.Change{Definition: d, Actor: "admin"})
	if err != nil {
		e.t.Fatal(err)
	}
	e.status(id, campaign.ActionStart)
	return id
}

func (e *env) status(id int64, action string) {
	e.t.Helper()
	c, err := e.svc.Get(e.t.Context(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.svc.SetStatus(e.t.Context(), id, c.Revision, action, "admin"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) stop(on bool) {
	e.t.Helper()
	if err := e.svc.SetStopped(e.t.Context(), on, "admin"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) inbox(userID string) []campaign.Message {
	e.t.Helper()
	m, err := e.svc.Messages(e.t.Context(), userID)
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

// call is a request of userID from an Android app that has the flag headers.
func (e *env) call(userID, method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if userID != "" {
		req.Header.Set("Authorization", "Bearer t-"+userID)
	}
	req.Header.Set("X-App-Platform", "android")
	req.Header.Set("X-App-Version", "1.0.0")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func pendingHeader(rec *httptest.ResponseRecorder) string {
	return rec.Header().Get(campaign.HeaderPending)
}

// everyone saves a segment of the Android accounts.
func (e *env) everyone() int64 {
	e.t.Helper()
	id, err := e.segments.Save(e.t.Context(), segment.Change{Name: "android", Actor: "admin", Definition: segment.Definition{
		Version: segment.Version, Root: segment.Node{Match: segment.MatchAll, Items: []segment.Node{{Type: segment.TypePlatform, Op: segment.OpIs, Value: "android"}}}}})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func users(e *env, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = e.user(fmt.Sprintf("u%04d", i), "vi")
	}
	return out
}

func isInvalid(err error, field string) bool {
	var v campaign.ValidationError
	return errors.As(err, &v) && v[field] != ""
}
