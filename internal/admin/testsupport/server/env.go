// Package server dựng dashboard trên database tạm cho test, đăng nhập và gửi request, form.
package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chatbot"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/account"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/heartbeat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/traffic"
	httpserver "github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

const (
	// TestPass is the password of the account "admin".
	TestPass = "correct horse battery staple"
	// BaseURL is the public address the dashboard is configured with.
	BaseURL = "https://pokepoke-dev.duckdns.org"
)

// TestWelcome is the welcome credit of a new account.
const TestWelcome = 20

// Env is one dashboard over a fresh database, and what is behind it.
type Env struct {
	Cfg       admin.Config // what Dash was built from
	Campaigns *campaign.Service
	H         http.Handler
	Dash      *admin.Handler
	Clk       *fakes.Clock
	DB        *db.DB
	Logs      *logbuf.Buffer
	Jobs      *jobstatus.Registry
	Stdout    *bytes.Buffer
	Reqs      *traffic.Recorder
	Host      *fakes.Machine
	Images    images.Store
	Cards     *fakes.Cards
}

// HashOf returns the bcrypt hash of pass.
func HashOf(t *testing.T, pass string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

// NewEnv builds a dashboard over a fresh database; mutate changes its configuration first.
func NewEnv(t *testing.T, mutate ...func(*admin.Config)) *Env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk := fakes.NewClock(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))
	e := &Env{Clk: clk, DB: d, Logs: logbuf.NewBuffer(logbuf.DefaultCapacity), Jobs: jobstatus.NewRegistry(clk), Stdout: &bytes.Buffer{}}
	logger := slog.New(logbuf.NewHandler(slog.NewJSONHandler(e.Stdout, nil), e.Logs))
	e.Reqs = traffic.NewRecorder(clk)
	e.Host = &fakes.Machine{}
	apps, err := appconfig.NewService(t.Context(), d, clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	features, err := flags.NewService(t.Context(), d, clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.Images = images.Store{Dir: t.TempDir()}
	credits := credit.NewService(d, TestWelcome, clk, logger)
	quizzes := quiz.NewService(d, credits, events.NewService(d, clk), quiz.NoEntitlements{}, e.Images,
		quiz.Config{DailyLimit: 10, Credit: 10, RetryCredit: 5, ImageBaseURL: BaseURL + "/images"}, clk, logger)
	engine, err := chatbot.NewEngine(d, clk, BaseURL+"/images", nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.Cards = fakes.NewCards(fakes.Artwork(t, true))
	shop := rewards.NewService(d, credits, events.NewService(d, clk), rewards.NoEntitlements{}, e.Cards, e.Images, BaseURL+"/images", clk, logger)
	gateway := payment.NewVirtualGateway(d, clk, logger)
	plans := payment.NewService(d, gateway, credits, events.NewService(d, clk),
		payment.Config{BaseURL: BaseURL, LinkSecret: []byte("0123456789abcdef0123456789abcdef")}, clk, logger)
	segments := segment.NewService(d, clk, segment.WithUsage(campaign.SegmentUsage))
	campaigns, err := campaign.NewService(t.Context(), d, segments, events.NewService(d, clk), clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.Campaigns = campaigns
	catalog := pokemon.NewService(d, nil, clk, BaseURL+"/images", logger) // no upstream: no page syncs
	t.Cleanup(catalog.Close)
	cfg := admin.Config{
		Campaigns:     campaigns,
		Rewards:       shop,
		Cards:         gateway,
		Transactions:  plans,
		Subscriptions: plans,
		Chatbot:       engine,
		ChatbotCost:   1,
		ChatbotStats:  chatbot.NewService(engine, d, credits, events.NewService(d, clk), 1, clk),
		Staff:         auth.NewStaffAccounts(d, "admin", clk, logger),
		Username:      "admin", PasswordHash: HashOf(t, TestPass), Env: "dev", Version: "abc1234",
		BaseURL: BaseURL + "/", DBPath: path, StartedAt: clk.Now().Add(-90 * time.Minute),
		PushTopics: []admin.Topic{{Name: "random-pokemon-dev", Interval: 12 * time.Hour}},
		Credits:    credits,
		Accounts:   account.NewService(d, clk),
		Quizzes:    quizzes,
		Journeys:   journey.NewService(d, clk),
		Segments:   segments,
		Catalog:    catalog, Devices: heartbeat.NewService(d, clk), PushHistory: push.NewHistory(d, clk), Events: events.NewService(d, clk),
		Apps: apps, Flags: features, Jobs: e.Jobs, Logs: e.Logs, Traffic: e.Reqs, Machine: e.Host, Clock: clk, Log: logger,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	e.Cfg = cfg
	e.Dash, err = admin.NewHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.serve()
	return e
}

func (e *Env) serve() {
	e.H = httpserver.NewHandlerWith(e.Cfg.Log, e.DB, []func(http.Handler) http.Handler{e.Reqs.Middleware}, e.Dash.Register)
}

// Restart builds the dashboard again from the same configuration, as a restart
// of the server does: sessions and the runs of submitted forms are forgotten.
func (e *Env) Restart(t *testing.T) {
	t.Helper()
	var err error
	if e.Dash, err = admin.NewHandler(e.Cfg); err != nil {
		t.Fatal(err)
	}
	e.serve()
}
