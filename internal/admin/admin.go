// Package admin serves the monitoring dashboard at /admin (docs/plan.md §8b):
// one account (ADMIN_USERNAME + a bcrypt ADMIN_PASSWORD_HASH), in-memory
// sessions, and nineteen server-rendered pages (overview, devices, users, push,
// traffic, log, app, features, credit, events, quizzes, chat, rewards, cards,
// transactions, subscriptions, journeys, segments, campaigns). Only the app, features, credit, quizzes,
// rewards, cards, transactions, subscriptions, segments and campaigns pages change data (the version
// gate, the feature flags, credit balances, quizzes, rewards, virtual card
// balances, refunds, test accounts, segments and campaigns).
// Without a password hash the dashboard is off: no /admin route is registered,
// so every /admin* path answers the router's 404.
package admin

// Dashboard web cho người vận hành, ở https://<env>/admin. App mobile KHÔNG dùng package này, nên đọc cuối cùng.
//
// Khác API cho app ở hai điểm:
//   - Trả HTML dựng sẵn ở server (templates/*.html), không phải JSON. Chỉ có một script tự viết (static/admin.js, mở hộp
//     thoại); không có nó thì mọi link và form vẫn chạy như trang thường.
//   - Đăng nhập bằng cookie thay cho Bearer token. Trình duyệt TỰ gửi cookie kèm mọi request, kể cả request do
//     trang web khác kích hoạt, nên cần chống CSRF (sameOrigin, csrfToken). App tự gắn header nên không gặp vấn đề này.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/machine"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/jobstatus"
)

const (
	// CookieName is the session cookie (Path=/admin).
	CookieName = "pp_admin"
	// SessionTTL is the absolute lifetime of a session.
	SessionTTL = 12 * time.Hour
	// LoginAttemptsPerMinute is the POST /admin/login limit per IP.
	LoginAttemptsPerMinute = 5
	// PageSize is the number of rows per table page.
	PageSize = 50

	loginPath = "/admin/login"

	contentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'"
)

//go:embed templates/*.html static/style.css static/admin.js
var assets embed.FS

// AppVersions is the app version gate (implemented by *appconfig.Service).
type AppVersions interface {
	Policy() appconfig.Policy
	Save(ctx context.Context, platform string, s appconfig.Settings, actor, requestID string) (bool, error)
	History(ctx context.Context, limit int) ([]db.AppConfigChange, error)
}

// Source is the read-only data the pages show (implemented by *db.DB).
type Source interface {
	CatalogSynced(ctx context.Context) (bool, error)
	AdminCatalogStats(ctx context.Context) (db.CatalogStats, error)
	CountActiveInstallations(ctx context.Context, sinceMillis int64) (int64, error)
	InstallationBreakdown(ctx context.Context, now time.Time) ([]db.BreakdownRow, error)
	ListInstallations(ctx context.Context, platform, flavor string, limit, offset int) ([]db.InstallationRow, int64, error)
	PushCountsSince(ctx context.Context, sinceMillis int64) (db.PushCounts, error)
	LastPushSends(ctx context.Context) (map[string]db.LastPushSend, error)
	AdminUserStats(ctx context.Context, now time.Time) (db.UserStats, error)
	TopFavourites(ctx context.Context, limit int) ([]db.FavouritePokemon, error)
	NewUsersPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
	NewInstallationsPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
	ListPushSends(ctx context.Context, topic, status string, limit, offset int) ([]db.PushSendRow, int64, error)
	EventCounts(ctx context.Context, daySince, weekSince int64) ([]db.EventCount, error)
	LatestEvents(ctx context.Context, name, source string, limit int) ([]db.EventRow, error)
	ChatIntentCounts(ctx context.Context, daySince, weekSince int64) ([]db.ChatIntentCount, error)
}

// Chat is the rule engine of the chatbot (implemented by *chat.Engine). The
// Chat page only asks it: nothing is charged or stored.
type Chat interface {
	Answer(ctx context.Context, query chat.Query) (chat.Reply, error)
	Rules() []chat.Rule
}

// Traffic is the request statistics (implemented by *traffic.Recorder).
type Traffic interface {
	Snapshot() traffic.Snapshot
}

// Machine reads the host (implemented by machine.System).
type Machine interface {
	Read() machine.Info
}

// Topic is a configured push topic.
type Topic struct {
	Name     string
	Interval time.Duration
}

// Config wires the dashboard.
type Config struct {
	Username     string // default "admin"
	PasswordHash string // bcrypt; empty = dashboard off
	Env          string
	Version      string
	// BaseURL is the public base URL of this environment; only its origin
	// (scheme://host) is used, for the Origin check and the Secure cookie flag.
	BaseURL    string
	DBPath     string // SQLite file, for its size on the overview
	StartedAt  time.Time
	PushTopics []Topic
	TrustProxy bool

	Apps    AppVersions  // app version gate: shown on Overview and Devices, edited on App
	Flags   FeatureFlags // feature flags, edited on Features
	Credits Credits      // credit balances, edited on Credit
	Quizzes Quizzes      // quizzes, made and switched on Quizzes
	Rewards Rewards      // the card shop, managed on Rewards
	Cards   Cards        // virtual cards of the simulated payment, managed on Cards
	// Transactions are the charges and refunds of that payment, on Transactions.
	Transactions Transactions
	// Subscriptions are the plans and the test accounts, on Subscriptions.
	Subscriptions Subscriptions
	// Chat answers the sentences tried on Chat; ChatCost is what the app would pay.
	Chat     Chat
	ChatCost int64
	// Journeys are the analyses of the Journeys page.
	Journeys Journeys
	// Segments are the user groups of the Segments page.
	Segments Segments
	// Campaigns are the CRM campaigns of the Campaigns page.
	Campaigns Campaigns
	Source    Source
	Traffic   Traffic
	Machine   Machine
	Jobs      *jobstatus.Registry
	Logs      *logbuf.Buffer
	Clock     clock.Clock
	Log       *slog.Logger
}

// Handler is the dashboard.
type Handler struct {
	cfg      Config
	origin   string
	secure   bool
	userSum  [32]byte
	sessions *sessions
	limiter  *attemptLimiter
	tmpl     map[string]*template.Template
	quizRuns onceRuns // one run per submitted quiz creation form
	// rewardRuns: one run per submitted add-reward or stock form.
	rewardRuns onceRuns
	cardRuns   onceRuns // one run per submitted card balance form
	refundRuns onceRuns // one run per submitted refund form
	testRuns   onceRuns // one run per submitted test account form
	demoRuns   onceRuns // one run per confirmed demo data form
	// segmentRuns: one run per confirmed save or delete of a segment.
	segmentRuns onceRuns
	// campaignRuns: one run per confirmed campaign form.
	campaignRuns onceRuns
}

// Validate checks that hash is a usable bcrypt hash.
func Validate(hash string) error {
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return fmt.Errorf("not a valid bcrypt hash: %w", err)
	}
	return nil
}

// New builds the dashboard. The password hash must be a valid bcrypt hash.
func New(cfg Config) (*Handler, error) {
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
	tmpl, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	return &Handler{
		cfg:      cfg,
		origin:   u.Scheme + "://" + u.Host,
		secure:   u.Scheme == "https",
		userSum:  sha256.Sum256([]byte(cfg.Username)),
		sessions: newSessions(cfg.Clock),
		limiter:  newAttemptLimiter(cfg.Clock, LoginAttemptsPerMinute, time.Minute),
		tmpl:     tmpl,
	}, nil
}

// Register adds the /admin routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/static/style.css", h.secured(h.static("static/style.css", "text/css; charset=utf-8")))
	mux.HandleFunc("GET /admin/static/admin.js", h.secured(h.static("static/admin.js", "text/javascript; charset=utf-8")))
	mux.HandleFunc("GET "+loginPath, h.secured(h.loginForm))
	mux.HandleFunc("POST "+loginPath, h.secured(h.login))
	mux.HandleFunc("POST /admin/logout", h.secured(h.logout))
	mux.HandleFunc("GET /admin", h.secured(h.authed(h.overview)))
	mux.HandleFunc("GET /admin/{$}", h.secured(h.authed(h.overview)))
	mux.HandleFunc("GET /admin/devices", h.secured(h.authed(h.devices)))
	mux.HandleFunc("GET /admin/users", h.secured(h.authed(h.users)))
	mux.HandleFunc("GET /admin/push", h.secured(h.authed(h.push)))
	mux.HandleFunc("GET /admin/traffic", h.secured(h.authed(h.traffic)))
	mux.HandleFunc("GET /admin/logs", h.secured(h.authed(h.logs)))
	mux.HandleFunc("GET "+appPath, h.secured(h.authed(h.app)))
	mux.HandleFunc("POST "+appPath, h.secured(h.authed(h.appReview)))
	mux.HandleFunc("POST "+appPath+"/apply", h.secured(h.authed(h.appApply)))
	mux.HandleFunc("GET "+featuresPath, h.secured(h.authed(h.features)))
	mux.HandleFunc("POST "+featuresPath, h.secured(h.authed(h.featureReview)))
	mux.HandleFunc("POST "+featuresPath+"/apply", h.secured(h.authed(h.featureApply)))
	mux.HandleFunc("POST "+featuresPath+"/users", h.secured(h.authed(h.featureUserAdd)))
	mux.HandleFunc("POST "+featuresPath+"/users/apply", h.secured(h.authed(h.featureUserAddApply)))
	mux.HandleFunc("POST "+featuresPath+"/users/remove", h.secured(h.authed(h.featureUserRemove)))
	mux.HandleFunc("POST "+featuresPath+"/users/remove/apply", h.secured(h.authed(h.featureUserRemoveApply)))
	mux.HandleFunc("GET "+eventsPath, h.secured(h.authed(h.events)))
	mux.HandleFunc("GET "+journeysPath, h.secured(h.authed(h.journeys)))
	mux.HandleFunc("POST "+journeysPath+"/find", h.secured(h.authed(h.journeysFind)))
	// Not merely hidden elsewhere: in qa and prod these paths do not exist.
	if h.demoAllowed() {
		mux.HandleFunc("POST "+journeysPath+"/demo", h.secured(h.authed(h.demoReview(false))))
		mux.HandleFunc("POST "+journeysPath+"/demo/apply", h.secured(h.authed(h.demoApply(false))))
		mux.HandleFunc("POST "+journeysPath+"/demo/remove", h.secured(h.authed(h.demoReview(true))))
		mux.HandleFunc("POST "+journeysPath+"/demo/remove/apply", h.secured(h.authed(h.demoApply(true))))
	}
	mux.HandleFunc("GET "+segmentsPath, h.secured(h.authed(h.segments)))
	mux.HandleFunc("GET "+segmentsPath+"/new", h.secured(h.authed(h.segmentNew)))
	mux.HandleFunc("GET "+segmentsPath+"/edit", h.secured(h.authed(h.segmentEdit)))
	mux.HandleFunc("POST "+segmentsPath, h.secured(h.authed(h.segmentPost)))
	mux.HandleFunc("POST "+segmentsPath+"/apply", h.secured(h.authed(h.segmentApply)))
	mux.HandleFunc("POST "+segmentsPath+"/delete", h.secured(h.authed(h.segmentDelete)))
	mux.HandleFunc("POST "+segmentsPath+"/delete/apply", h.secured(h.authed(h.segmentDeleteApply)))
	mux.HandleFunc("GET "+campaignsPath, h.secured(h.authed(h.campaigns)))
	mux.HandleFunc("GET "+campaignsPath+"/new", h.secured(h.authed(h.campaignNew)))
	mux.HandleFunc("GET "+campaignsPath+"/edit", h.secured(h.authed(h.campaignEdit)))
	mux.HandleFunc("GET "+campaignsPath+"/preview", h.secured(h.authed(h.campaignPreview)))
	mux.HandleFunc("GET "+campaignsPath+"/test", h.secured(h.authed(h.campaignTestForm)))
	mux.HandleFunc("GET "+campaignsPath+"/report", h.secured(h.authed(h.campaignReport)))
	mux.HandleFunc("POST "+campaignsPath, h.secured(h.authed(h.campaignReview)))
	mux.HandleFunc("POST "+campaignsPath+"/apply", h.secured(h.authed(h.campaignApply)))
	mux.HandleFunc("POST "+campaignsPath+"/status", h.secured(h.authed(h.campaignStatus)))
	mux.HandleFunc("POST "+campaignsPath+"/status/apply", h.secured(h.authed(h.campaignStatusApply)))
	mux.HandleFunc("POST "+campaignsPath+"/stop", h.secured(h.authed(h.campaignStop)))
	mux.HandleFunc("POST "+campaignsPath+"/stop/apply", h.secured(h.authed(h.campaignStopApply)))
	mux.HandleFunc("POST "+campaignsPath+"/test", h.secured(h.authed(h.campaignTestReview)))
	mux.HandleFunc("POST "+campaignsPath+"/test/apply", h.secured(h.authed(h.campaignTestApply)))
	mux.HandleFunc("GET "+chatPath, h.secured(h.authed(h.chat)))
	mux.HandleFunc("POST "+chatPath, h.secured(h.authed(h.chatTry)))
	mux.HandleFunc("GET "+creditPath, h.secured(h.authed(h.credit)))
	mux.HandleFunc("POST "+creditPath, h.secured(h.authed(h.creditReview)))
	mux.HandleFunc("POST "+creditPath+"/find", h.secured(h.authed(h.creditFind)))
	mux.HandleFunc("POST "+creditPath+"/apply", h.secured(h.authed(h.creditApply)))
	mux.HandleFunc("GET "+quizzesPath, h.secured(h.authed(h.quizzes)))
	mux.HandleFunc("GET "+quizzesPath+"/new", h.secured(h.authed(h.quizNew)))
	mux.HandleFunc("POST "+quizzesPath, h.secured(h.authed(h.quizCreateReview)))
	mux.HandleFunc("POST "+quizzesPath+"/apply", h.secured(h.authed(h.quizCreate)))
	mux.HandleFunc("POST "+quizzesPath+"/bulk", h.secured(h.authed(h.quizBulkReview)))
	mux.HandleFunc("POST "+quizzesPath+"/bulk/apply", h.secured(h.authed(h.quizBulk)))
	mux.HandleFunc("POST "+quizzesPath+"/switch", h.secured(h.authed(h.quizSwitch(false))))
	mux.HandleFunc("POST "+quizzesPath+"/switch/apply", h.secured(h.authed(h.quizSwitch(true))))
	mux.HandleFunc("GET "+rewardsPath, h.secured(h.authed(h.rewards)))
	mux.HandleFunc("POST "+rewardsPath, h.secured(h.authed(h.rewardCreateReview)))
	mux.HandleFunc("POST "+rewardsPath+"/apply", h.secured(h.authed(h.rewardCreate)))
	mux.HandleFunc("POST "+rewardsPath+"/edit", h.secured(h.authed(h.rewardEdit(false))))
	mux.HandleFunc("POST "+rewardsPath+"/edit/apply", h.secured(h.authed(h.rewardEdit(true))))
	mux.HandleFunc("POST "+rewardsPath+"/stock", h.secured(h.authed(h.rewardStockReview)))
	mux.HandleFunc("POST "+rewardsPath+"/stock/apply", h.secured(h.authed(h.rewardStock)))
	mux.HandleFunc("POST "+rewardsPath+"/switch", h.secured(h.authed(h.rewardSwitch(false))))
	mux.HandleFunc("POST "+rewardsPath+"/switch/apply", h.secured(h.authed(h.rewardSwitch(true))))
	mux.HandleFunc("GET "+cardsPath, h.secured(h.authed(h.cards)))
	mux.HandleFunc("POST "+cardsPath, h.secured(h.authed(h.cardReview)))
	mux.HandleFunc("POST "+cardsPath+"/apply", h.secured(h.authed(h.cardApply)))
	mux.HandleFunc("GET "+subscriptionsPath, h.secured(h.authed(h.subscriptions)))
	mux.HandleFunc("POST "+subscriptionsPath, h.secured(h.authed(h.testReview)))
	mux.HandleFunc("POST "+subscriptionsPath+"/find", h.secured(h.authed(h.subscriptionsFind)))
	mux.HandleFunc("POST "+subscriptionsPath+"/apply", h.secured(h.authed(h.testApply)))
	mux.HandleFunc("GET "+transactionsPath, h.secured(h.authed(h.transactions)))
	mux.HandleFunc("POST "+transactionsPath, h.secured(h.authed(h.refundReview)))
	mux.HandleFunc("POST "+transactionsPath+"/find", h.secured(h.authed(h.transactionsFind)))
	mux.HandleFunc("POST "+transactionsPath+"/apply", h.secured(h.authed(h.refundApply)))
}

// secured adds the security headers and the same-origin check for POST.
//
// Các header này ra lệnh cho trình duyệt: không cache, không cho nhúng vào iframe, chỉ nạp tài nguyên cùng trang.
func (h *Handler) secured(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Content-Security-Policy", contentPolicy)
		hd.Set("Referrer-Policy", "same-origin")
		if r.Method == http.MethodPost && !h.sameOrigin(r) {
			h.cfg.Log.WarnContext(r.Context(), "admin: cross-origin POST rejected", "requestId", httpx.RequestIDFrom(r.Context()), "path", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// sameOrigin is the CSRF check on top of SameSite=Strict: a present Origin
// must equal the public origin; without one, a browser-sent Sec-Fetch-Site
// must not be cross-site (plain clients such as curl send neither).
// Browsers send "Origin: null" for a same-origin form POST under some
// referrer policies (no-referrer), so a null Origin is accepted only when the
// browser-set Sec-Fetch-Site says same-origin.
func (h *Handler) sameOrigin(r *http.Request) bool {
	s := r.Header.Get("Sec-Fetch-Site")
	switch o := r.Header.Get("Origin"); o {
	case "":
	case "null":
		return s == "same-origin"
	default:
		return o == h.origin
	}
	if s != "" {
		return s == "same-origin" || s == "none"
	}
	return true
}

// authed redirects to the login page unless the request carries a live session.
func (h *Handler) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.loggedIn(r) {
			http.Redirect(w, r, loginPath, http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (h *Handler) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(CookieName)
	return err == nil && h.sessions.valid(c.Value)
}

// static serves an embedded file.
func (h *Handler) static(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := assets.ReadFile(name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		// Pages link these files with ?v=<build version>, so a deploy changes the URL.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(b) // a failed write means the client went away
	}
}

func (h *Handler) loginForm(w http.ResponseWriter, r *http.Request) {
	if h.loggedIn(r) {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	h.render(w, r, http.StatusOK, "login", h.page(r, "", nil))
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	ip := httpx.ClientIP(r, h.cfg.TrustProxy)
	rid := httpx.RequestIDFrom(r.Context())
	if wait, ok := h.limiter.allow(ip); !ok {
		h.cfg.Log.WarnContext(r.Context(), "admin login rate limited", "requestId", rid, "ip", ip)
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Seconds()+0.999))))
		http.Error(w, "too many login attempts, try again in a minute", http.StatusTooManyRequests)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	user, pass := r.PostFormValue("username"), r.PostFormValue("password")
	// Both checks always run, so a wrong username costs the same as a wrong password.
	sum := sha256.Sum256([]byte(user))
	// So sánh thời gian cố định: `==` dừng ở ký tự sai đầu tiên, kẻ tấn công đo thời gian có thể đoán dần.
	userOK := subtle.ConstantTimeCompare(sum[:], h.userSum[:]) == 1
	passOK := bcrypt.CompareHashAndPassword([]byte(h.cfg.PasswordHash), []byte(pass)) == nil
	if !userOK || !passOK {
		h.cfg.Log.WarnContext(r.Context(), "admin login failed", "requestId", rid, "ip", ip)
		p := h.page(r, "", nil)
		p.Error = "Invalid username or password."
		h.render(w, r, http.StatusUnauthorized, "login", p)
		return
	}
	token, err := h.sessions.create()
	if err != nil {
		h.cfg.Log.ErrorContext(r.Context(), "admin: create session failed", "requestId", rid, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.cfg.Log.InfoContext(r.Context(), "admin login ok", "requestId", rid, "ip", ip)
	http.SetCookie(w, h.cookie(token, int(SessionTTL.Seconds())))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		h.sessions.delete(c.Value)
	}
	http.SetCookie(w, h.cookie("", -1))
	http.Redirect(w, r, loginPath, http.StatusSeeOther)
}

func (h *Handler) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure follows the base URL scheme on purpose: plain http only for local development
		Name: CookieName, Value: value, Path: "/admin", MaxAge: maxAge,
		HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteStrictMode,
	}
}

// page is the data shared by every template.
type page struct {
	Title    string
	Active   string // nav item
	Env      string
	Version  string
	LoggedIn bool
	Refresh  bool      // auto-refresh every 30 s
	Error    string    // banner
	Now      time.Time // from the injected Clock; base of relative times
	Data     any
}

func (h *Handler) page(r *http.Request, active string, data any) page {
	return page{Active: active, Env: h.cfg.Env, Version: h.cfg.Version, LoggedIn: h.loggedIn(r), Now: h.cfg.Clock.Now(), Data: data}
}

// Dựng ra bộ nhớ trước rồi mới gửi: template lỗi giữa chừng thì vẫn trả được 500 thay vì nửa trang HTML.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	var buf bytes.Buffer
	if err := h.tmpl[name].ExecuteTemplate(&buf, "layout", p); err != nil {
		h.cfg.Log.ErrorContext(r.Context(), "admin: render failed", "requestId", httpx.RequestIDFrom(r.Context()), "page", name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes()) // a failed write means the client went away
}

// loadErr records a data-loading failure: logged, and shown as a banner
// without the raw error (the log page has it).
func (h *Handler) loadErr(r *http.Request, what string, err error, errs *[]string) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: load failed", "requestId", httpx.RequestIDFrom(r.Context()), "what", what, "error", err)
	*errs = append(*errs, what)
}

func (h *Handler) withErrors(p page, errs []string) page {
	if len(errs) > 0 {
		p.Error = "Could not load: " + strings.Join(errs, ", ") + " (see the log page)."
	}
	return p
}
