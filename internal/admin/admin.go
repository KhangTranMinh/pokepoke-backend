// Package admin serves the dashboard at /admin (docs/design.md §8b):
// the account of the environment file (ADMIN_USERNAME + a bcrypt
// ADMIN_PASSWORD_HASH) opens everything, staff accounts one area; in-memory
// sessions, and server-rendered pages in five areas. This package only wires them:
//
//   - auth: sign-in, staff accounts, what each may open, CSRF, headers;
//   - sharedui: layout, menu, formatting, dialogs, form helpers;
//   - pages/login: the sign-in form; pages/home: the list of the areas; pages/staff: the staff accounts;
//   - pages/<area>/<page>: one folder per page, with its templates and
//     tests. A page declares what it needs and never imports another page.
//
// Without a password hash the dashboard is off: no /admin route is registered,
// so every /admin* path answers the router's 404.
package admin

// Dashboard web cho người vận hành, ở https://<env>/admin. App mobile KHÔNG dùng package này, nên đọc cuối cùng.
//
// Trả HTML dựng sẵn ở server (template của từng trang), không phải JSON. Chỉ có một script tự viết
// (sharedui/static/admin.js, mở hộp thoại); không có nó thì mọi link và form vẫn chạy như trang thường.
//
// Thêm một trang = một thư mục trong pages/<khu>/, một dòng ở sharedui/menu/menu.go, một dòng ở Register bên dưới.

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/crm/campaigns"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/crm/journeys"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/crm/segments"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/home"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/login"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/money/cards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/money/subscriptions"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/money/transactions"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/logs"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/overview"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/accounts"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/chatbot"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/devices"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/quizzes"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/release/appversions"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/staff"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
)

const (
	// CookieName is the session cookie (Path=/admin).
	CookieName = auth.CookieName
	// SessionTTL is the absolute lifetime of a session.
	SessionTTL = auth.SessionTTL
	// LoginAttemptsPerMinute is the POST /admin/login limit per IP.
	LoginAttemptsPerMinute = auth.LoginAttemptsPerMinute
	// PageSize is the number of rows per table page.
	PageSize = table.PageSize
)

// What the pages need, put together from what each page declares. The services
// given in Config have these methods.
type (
	// AppVersions is the app version gate (*appconfig.Service).
	AppVersions interface {
		appversions.Apps
		overview.Apps
		devices.Apps
	}
	// Devices are the installations of the app (*heartbeat.Service).
	Devices interface {
		overview.Devices
		accounts.Devices
		devices.Devices
	}
	// PushHistory is what the push topics have sent (*push.History).
	PushHistory interface {
		overview.Pushes
		push.History
	}
	// FeatureFlags are the feature flags (*flags.Service).
	FeatureFlags interface {
		flags.Flags
		campaigns.Flags
	}
	// Credits is the credit ledger (*credit.Service).
	Credits interface {
		credit.Credits
		journeys.Credits
		transactions.Credits
	}
	// Accounts finds and counts user accounts (*account.Service).
	Accounts interface {
		accounts.Users
		flags.Accounts
		journeys.Accounts
		credit.Accounts
		transactions.Accounts
		subscriptions.Accounts
	}
	// Subscriptions are the plans and test accounts (*payment.Service).
	Subscriptions interface {
		subscriptions.Subscriptions
		journeys.Plans
		campaigns.Testers
	}
	// Cards are the virtual cards of the simulated payment (*payment.VirtualGateway).
	Cards interface {
		cards.Cards
		transactions.Cards
	}
	// Segments are the user groups (*segment.Service).
	Segments interface {
		segments.Segments
		campaigns.Segments
	}
	// Topic is a configured push topic.
	Topic = push.Topic
)

// Config wires the dashboard.
type Config struct {
	Username     string              // default "admin"
	PasswordHash string              // bcrypt; empty = dashboard off
	Staff        *auth.StaffAccounts // the accounts that open one area
	Env          string
	Version      string
	// BaseURL is the public base URL of this environment; only its origin
	// (scheme://host) is used, for the Origin check and the Secure cookie flag.
	BaseURL    string
	DBPath     string // SQLite file, for its size on the overview
	StartedAt  time.Time
	PushTopics []Topic
	TrustProxy bool

	Apps     AppVersions  // app version gate: shown on Overview and Devices, edited on App
	Flags    FeatureFlags // feature flags, edited on Features
	Credits  Credits      // credit balances, edited on Credit
	Accounts Accounts     // finds an account by id or email
	Quizzes  quizzes.Quizzes
	Rewards  rewards.Rewards // the card shop
	Cards    Cards
	// Transactions are the charges and refunds of the payment.
	Transactions  transactions.Transactions
	Subscriptions Subscriptions
	// Chatbot answers the sentences tried on Chatbot; ChatbotCost is what the app would pay.
	Chatbot      chatbot.Chatbot
	ChatbotCost  int64
	ChatbotStats chatbot.Stats
	Journeys     journeys.Journeys
	Segments     Segments
	Campaigns    campaigns.Campaigns
	Catalog      overview.Catalog // the Pokémon data
	Devices      Devices
	PushHistory  PushHistory
	Events       events.Events
	Traffic      traffic.Traffic
	Machine      overview.Machine
	Jobs         *jobstatus.Registry
	Logs         *logbuf.Buffer
	Clock        clock.Clock
	Log          *slog.Logger
}

// route is one signed-in route of a page.
type route struct {
	pattern string
	handler http.HandlerFunc
}

// Handler is the dashboard.
type Handler struct {
	guard  *auth.Guard
	site   *sharedui.Site
	routes []route
	login  *login.Page
}

// Validate checks that hash is a usable bcrypt hash.
func Validate(hash string) error {
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return fmt.Errorf("not a valid bcrypt hash: %w", err)
	}
	return nil
}

// page is what every page package gives.
type page interface{ Routes(handle sharedui.Handle) }

// NewHandler builds the dashboard and parses every template. The password hash must
// be a valid bcrypt hash.
func NewHandler(cfg Config) (*Handler, error) {
	if err := Validate(cfg.PasswordHash); err != nil {
		return nil, err
	}
	if cfg.Username == "" {
		cfg.Username = "admin"
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("admin base url %q must be http(s)://host", cfg.BaseURL)
	}
	h := &Handler{guard: auth.NewGuard(auth.Config{
		Username: cfg.Username, PasswordHash: cfg.PasswordHash, Origin: u.Scheme + "://" + u.Host, Secure: u.Scheme == "https",
		TrustProxy: cfg.TrustProxy, Clock: cfg.Clock, Log: cfg.Log, Staff: cfg.Staff,
	})}
	h.site, err = sharedui.NewSite(sharedui.Config{Env: cfg.Env, Version: cfg.Version, Clock: cfg.Clock, Log: cfg.Log, Session: h.guard})
	if err != nil {
		return nil, err
	}
	// The one page without Authed (see Register): it is how one gets in.
	if h.login, err = login.NewPage(h.site, h.guard); err != nil {
		return nil, err
	}
	if err := h.build(cfg); err != nil {
		return nil, err
	}
	return h, nil
}

// build makes every page behind the sign-in: one line each.
func (h *Handler) build(cfg Config) error {
	s := h.site
	var errs []error
	add := func(p page, err error) {
		if err != nil {
			errs = append(errs, err)
			return
		}
		p.Routes(func(pattern string, fn http.HandlerFunc) { h.routes = append(h.routes, route{pattern, fn}) })
	}
	add(home.NewPage(s))
	add(staff.NewPage(s, cfg.Staff, h.guard))
	add(overview.NewPage(s, overview.Deps{Catalog: cfg.Catalog, Devices: cfg.Devices, Pushes: cfg.PushHistory, Apps: cfg.Apps, Machine: cfg.Machine, Jobs: cfg.Jobs, StartedAt: cfg.StartedAt, DBPath: cfg.DBPath}))
	add(traffic.NewPage(s, traffic.Deps{Traffic: cfg.Traffic}))
	add(logs.NewPage(s, logs.Deps{Buffer: cfg.Logs}))
	add(push.NewPage(s, push.Deps{History: cfg.PushHistory, Jobs: cfg.Jobs, Topics: cfg.PushTopics}))
	add(accounts.NewPage(s, accounts.Deps{Users: cfg.Accounts, Devices: cfg.Devices}))
	add(devices.NewPage(s, devices.Deps{Devices: cfg.Devices, Apps: cfg.Apps}))
	add(quizzes.NewPage(s, quizzes.Deps{Quizzes: cfg.Quizzes}))
	add(chatbot.NewPage(s, chatbot.Deps{Chatbot: cfg.Chatbot, Cost: cfg.ChatbotCost, Stats: cfg.ChatbotStats}))
	add(rewards.NewPage(s, rewards.Deps{Rewards: cfg.Rewards}))
	add(events.NewPage(s, events.Deps{Events: cfg.Events}))
	add(journeys.NewPage(s, journeys.Deps{Journeys: cfg.Journeys, Credits: cfg.Credits, Accounts: cfg.Accounts, Plans: cfg.Subscriptions}))
	add(segments.NewPage(s, segments.Deps{Segments: cfg.Segments}))
	add(campaigns.NewPage(s, campaigns.Deps{Campaigns: cfg.Campaigns, Flags: cfg.Flags, Segments: cfg.Segments, Testers: cfg.Subscriptions}))
	add(flags.NewPage(s, flags.Deps{Flags: cfg.Flags, Accounts: cfg.Accounts}))
	add(appversions.NewPage(s, appversions.Deps{Apps: cfg.Apps}))
	add(credit.NewPage(s, credit.Deps{Credits: cfg.Credits, Accounts: cfg.Accounts}))
	add(transactions.NewPage(s, transactions.Deps{Transactions: cfg.Transactions, Credits: cfg.Credits, Accounts: cfg.Accounts, Cards: cfg.Cards}))
	add(subscriptions.NewPage(s, subscriptions.Deps{Subscriptions: cfg.Subscriptions, Accounts: cfg.Accounts}))
	add(cards.NewPage(s, cards.Deps{Cards: cfg.Cards}))
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// Register adds the /admin routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/static/style.css", h.guard.Secured(sharedui.Static("static/style.css", "text/css; charset=utf-8")))
	mux.HandleFunc("GET /admin/static/admin.js", h.guard.Secured(sharedui.Static("static/admin.js", "text/javascript; charset=utf-8")))
	h.login.Routes(func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, h.guard.Secured(fn)) })
	for _, r := range h.routes {
		_, path, _ := strings.Cut(r.pattern, " ")
		mux.HandleFunc(r.pattern, h.guard.Secured(h.guard.Authed(path, r.handler)))
	}
}
