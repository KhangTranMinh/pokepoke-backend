package admin

// Mỗi hàm một trang: lấy số liệu -> đổ vào struct xxxData -> render template cùng tên. Một phần số liệu lỗi thì
// trang vẫn hiện phần còn lại kèm banner (loadErr), vì dashboard cần nhất là lúc có sự cố.

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/jobstatus"
)

// ---- templates ----

var pageNames = []string{"login", "overview", "devices", "users", "push", "traffic", "logs", "app", "features", "credit", "events", "quizzes", "chat", "rewards", "cards", "transactions", "subscriptions", "journeys", "segments", "campaigns"}

// Hàm gọi được trong file .html, ví dụ {{bytes .DBSize}}.
var funcs = template.FuncMap{
	"menu":      func() []navGroup { return navigation },
	"title":     pageTitle,
	"money":     moneyTabs,
	"abs":       absTime,
	"inc":       func(i int) int { return i + 1 },
	"when":      newMoment,
	"next":      nextMoment,
	"ms":        msTime,
	"vnd":       vnd,
	"cols":      columns,
	"job":       jobHelp,
	"state":     jobPill,
	"push":      pushPill,
	"level":     levelPill,
	"yesno":     yesNoPill,
	"short":     shortID,
	"steplabel": journey.Label,
	"vntime":    func(t time.Time) string { return vnTime(t, "2006-01-02 15:04:05") },
	"vnclock":   func(t time.Time) string { return vnTime(t, "15:04:05") },
	"dur":       humanDuration,
	"bytes":     func(n int64) string { return byteSize(uint64(max(0, n))) },
	"ubytes":    byteSize,
	"changed":   changedAt,
}

// byteSize formats a size with binary units.
func byteSize(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n)/unit, 0
	for f >= unit && i < 3 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %ciB", f, "KMGT"[i])
}

func parseTemplates() (map[string]*template.Template, error) {
	base, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/chart.html")
	if err != nil {
		return nil, fmt.Errorf("parse admin layout: %w", err)
	}
	out := make(map[string]*template.Template, len(pageNames))
	for _, n := range pageNames {
		c, err := base.Clone()
		if err != nil {
			return nil, fmt.Errorf("clone admin layout: %w", err)
		}
		files := []string{"templates/" + n + ".html"}
		if n == "campaigns" {
			files = append(files, "templates/campaigns_report.html")
		}
		if out[n], err = c.ParseFS(assets, files...); err != nil {
			return nil, fmt.Errorf("parse admin page %s: %w", n, err)
		}
	}
	return out, nil
}

// ---- paging ----

// pager is the data of the simple Prev / Next links under a table.
type pager struct {
	Page, Pages int
	Total       int64
	PrevURL     string // "" = no previous page
	NextURL     string
}

// pageParam reads ?page= (1-based, default 1).
func pageParam(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func newPager(path string, q url.Values, page int, total int64) pager {
	pages := max(1, int((total+PageSize-1)/PageSize))
	link := func(p int) string {
		v := url.Values{}
		for k, vals := range q {
			v[k] = vals
		}
		if p > 1 {
			v.Set("page", strconv.Itoa(p))
		} else {
			v.Del("page")
		}
		if enc := v.Encode(); enc != "" {
			return path + "?" + enc
		}
		return path
	}
	pg := pager{Page: page, Pages: pages, Total: total}
	if page > 1 {
		pg.PrevURL = link(page - 1)
	}
	if page < pages {
		pg.NextURL = link(page + 1)
	}
	return pg
}

// oneOf returns v when it is one of allowed, else "".
func oneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

// ---- overview ----

type overviewData struct {
	Env, Version   string
	StartedAt      time.Time
	Uptime         time.Duration
	DBSize         int64 // bytes incl. -wal; -1 = unknown
	Ready          bool
	Catalog        db.CatalogStats
	CatalogSynced  string
	Jobs           []jobstatus.Job
	JobErrors      int // jobs whose last finished run failed
	Active24h      int64
	Active7d       int64
	PushSent24h    int64
	PushFailed24h  int64
	PushPending24h int64
	Machine        machineData
	Apps           []appconfig.Info // android, ios
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.cfg.Clock.Now()
	d := overviewData{Env: h.cfg.Env, Version: h.cfg.Version, StartedAt: h.cfg.StartedAt, Uptime: now.Sub(h.cfg.StartedAt), DBSize: h.dbSize(), Jobs: h.cfg.Jobs.Snapshot(),
		Machine: newMachineData(now, h.cfg.Machine.Read())}
	policy := h.cfg.Apps.Policy()
	for _, platform := range appPlatforms {
		info, _ := policy.Info(platform) // both platforms are known
		d.Apps = append(d.Apps, info)
	}
	for _, j := range d.Jobs {
		if j.LastError != "" {
			d.JobErrors++
		}
	}
	var errs []string
	src := h.cfg.Source
	if ok, err := src.CatalogSynced(ctx); err != nil {
		h.loadErr(r, "readiness", err, &errs)
	} else {
		d.Ready = ok
	}
	if c, err := src.AdminCatalogStats(ctx); err != nil {
		h.loadErr(r, "catalog", err, &errs)
	} else {
		d.Catalog = c
	}
	var err error
	if d.Active24h, err = src.CountActiveInstallations(ctx, now.Add(-24*time.Hour).UnixMilli()); err != nil {
		h.loadErr(r, "devices 24h", err, &errs)
	}
	if d.Active7d, err = src.CountActiveInstallations(ctx, now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		h.loadErr(r, "devices 7d", err, &errs)
	}
	if pc, err := src.PushCountsSince(ctx, now.Add(-24*time.Hour).UnixMilli()); err != nil {
		h.loadErr(r, "push counts", err, &errs)
	} else {
		d.PushSent24h, d.PushFailed24h, d.PushPending24h = pc.Sent, pc.Failed, pc.Pending
	}
	p := h.withErrors(h.page(r, "overview", d), errs)
	p.Refresh = true
	h.render(w, r, http.StatusOK, "overview", p)
}

// dbSize is the size of the database file plus its WAL (-1 when unknown).
func (h *Handler) dbSize() int64 {
	if h.cfg.DBPath == "" {
		return -1
	}
	st, err := os.Stat(h.cfg.DBPath)
	if err != nil {
		return -1
	}
	n := st.Size()
	if w, err := os.Stat(h.cfg.DBPath + "-wal"); err == nil {
		n += w.Size()
	}
	return n
}

// ---- devices ----

// installationRow is a row of the installations table.
type installationRow struct {
	db.InstallationRow
	BelowMin bool // the app version is below the configured minimum
}

type devicesData struct {
	Breakdown        []db.BreakdownRow
	Totals           activeTotals
	Shares           []share
	Rows             []installationRow
	Platform, Flavor string
	Platforms        []string
	Flavors          []string
	Pager            pager
}

func (h *Handler) devices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	d := devicesData{
		Platform:  oneOf(q.Get("platform"), "android", "ios"),
		Flavor:    oneOf(q.Get("flavor"), "dev", "qa", "stg", "prod"),
		Platforms: []string{"android", "ios"},
		Flavors:   []string{"dev", "qa", "stg", "prod"},
	}
	var errs []string
	var err error
	if d.Breakdown, err = h.cfg.Source.InstallationBreakdown(ctx, h.cfg.Clock.Now()); err != nil {
		h.loadErr(r, "device counts", err, &errs)
	}
	d.Totals, d.Shares = summarise(d.Breakdown)
	pg := pageParam(r)
	rows, total, err := h.cfg.Source.ListInstallations(ctx, d.Platform, d.Flavor, PageSize, (pg-1)*PageSize)
	if err != nil {
		h.loadErr(r, "devices", err, &errs)
	}
	policy := h.cfg.Apps.Policy()
	for _, row := range rows {
		d.Rows = append(d.Rows, installationRow{InstallationRow: row, BelowMin: policy.Outdated(row.Platform, row.AppVersion)})
	}
	fq := url.Values{}
	if d.Platform != "" {
		fq.Set("platform", d.Platform)
	}
	if d.Flavor != "" {
		fq.Set("flavor", d.Flavor)
	}
	d.Pager = newPager("/admin/devices", fq, pg, total)
	h.render(w, r, http.StatusOK, "devices", h.withErrors(h.page(r, "devices", d), errs))
}

// ---- push ----

type topicRow struct {
	Name     string
	Interval time.Duration
	Next     time.Time // zero = unknown
	LastSlot int64     // epoch millis, 0 = no send yet
	LastOK   string    // status of the newest slot
	Job      jobstatus.Job
}

type pushData struct {
	Topics         []topicRow
	Sent7d         int64
	Failed7d       int64
	Pending7d      int64
	SuccessRate    string // of the finished sends of the last 7 days
	Rows           []db.PushSendRow
	Topic, Status  string
	TopicOptions   []string
	StatusOptions  []string
	Pager          pager
	PushConfigured bool
}

func (h *Handler) push(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.cfg.Clock.Now()
	q := r.URL.Query()
	d := pushData{PushConfigured: len(h.cfg.PushTopics) > 0, StatusOptions: []string{db.PushSent, db.PushFailed, db.PushPending}}
	topicNames := make([]string, len(h.cfg.PushTopics))
	for i, t := range h.cfg.PushTopics {
		topicNames[i] = t.Name
	}
	d.TopicOptions = topicNames
	d.Topic = oneOf(q.Get("topic"), topicNames...)
	d.Status = oneOf(q.Get("status"), d.StatusOptions...)

	var errs []string
	last, err := h.cfg.Source.LastPushSends(ctx)
	if err != nil {
		h.loadErr(r, "last push sends", err, &errs)
	}
	jobs := map[string]jobstatus.Job{}
	for _, j := range h.cfg.Jobs.Snapshot() {
		jobs[j.Name] = j
	}
	for _, t := range h.cfg.PushTopics {
		j := jobs[push.JobName(t.Name)]
		row := topicRow{Name: t.Name, Interval: t.Interval, Next: j.NextRun, Job: j}
		if l, ok := last[t.Name]; ok {
			row.LastSlot, row.LastOK = l.SlotAt, l.Status
		}
		d.Topics = append(d.Topics, row)
	}
	if pc, err := h.cfg.Source.PushCountsSince(ctx, now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		h.loadErr(r, "push counts", err, &errs)
	} else {
		d.Sent7d, d.Failed7d, d.Pending7d = pc.Sent, pc.Failed, pc.Pending
	}
	d.SuccessRate = successRate(d.Sent7d, d.Failed7d)
	pg := pageParam(r)
	rows, total, err := h.cfg.Source.ListPushSends(ctx, d.Topic, d.Status, PageSize, (pg-1)*PageSize)
	if err != nil {
		h.loadErr(r, "push sends", err, &errs)
	}
	d.Rows = rows
	fq := url.Values{}
	if d.Topic != "" {
		fq.Set("topic", d.Topic)
	}
	if d.Status != "" {
		fq.Set("status", d.Status)
	}
	d.Pager = newPager("/admin/push", fq, pg, total)
	h.render(w, r, http.StatusOK, "push", h.withErrors(h.page(r, "push", d), errs))
}

// ---- logs ----

type logsData struct {
	Entries   []logRow
	Level     string // minimum level filter
	RequestID string
	Query     string
	Levels    []string
	Total     int // entries matching the filter
	Held      int // entries in the buffer
	Capacity  int
	Detail    *logDetail
	Pager     pager
}

// logRow is a table row: the entry and the link that opens its JSON.
type logRow struct {
	logbuf.Entry
	URL        string
	RequestURL string // all lines of the same request ("" = no request id)
	Selected   bool   // its JSON is open
}

type logDetail struct {
	ID       uint64
	Pretty   string
	CloseURL string // the same list without the detail
}

func (h *Handler) logs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := logsData{
		Level:     oneOf(strings.ToUpper(q.Get("level")), "DEBUG", "INFO", "WARN", "ERROR"),
		RequestID: strings.TrimSpace(q.Get("requestId")),
		Query:     strings.TrimSpace(q.Get("q")),
		Levels:    []string{"INFO", "WARN", "ERROR"},
		Held:      h.cfg.Logs.Len(),
		Capacity:  logbuf.DefaultCapacity,
	}
	if id, err := strconv.ParseUint(q.Get("id"), 10, 64); err == nil {
		if e, ok := h.cfg.Logs.Get(id); ok {
			d.Detail = &logDetail{ID: e.ID, Pretty: prettyJSON(e.JSON)}
		}
	}
	all := h.cfg.Logs.Entries(logbuf.Filter{MinLevel: d.Level, RequestID: d.RequestID, Contains: d.Query})
	d.Total = len(all)
	pg := pageParam(r)
	lo := min((pg-1)*PageSize, len(all))
	fq := url.Values{}
	if d.Level != "" {
		fq.Set("level", d.Level)
	}
	if d.RequestID != "" {
		fq.Set("requestId", d.RequestID)
	}
	if d.Query != "" {
		fq.Set("q", d.Query)
	}
	d.Pager = newPager("/admin/logs", fq, pg, int64(len(all)))
	if d.Detail != nil {
		d.Detail.CloseURL = "/admin/logs"
		v := url.Values{}
		for k, vals := range fq {
			v[k] = vals
		}
		if pg > 1 {
			v.Set("page", strconv.Itoa(pg))
		}
		if len(v) > 0 {
			d.Detail.CloseURL += "?" + v.Encode()
		}
	}
	for _, e := range all[lo:min(lo+PageSize, len(all))] {
		v := url.Values{}
		for k, vals := range fq {
			v[k] = vals
		}
		if pg > 1 {
			v.Set("page", strconv.Itoa(pg))
		}
		v.Set("id", strconv.FormatUint(e.ID, 10))
		row := logRow{Entry: e, URL: "/admin/logs?" + v.Encode(), Selected: d.Detail != nil && d.Detail.ID == e.ID}
		if e.RequestID != "" {
			row.RequestURL = "/admin/logs?" + url.Values{"requestId": {e.RequestID}}.Encode()
		}
		d.Entries = append(d.Entries, row)
	}
	h.render(w, r, http.StatusOK, "logs", h.page(r, "logs", d))
}

func prettyJSON(s string) string {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return s
	}
	return string(b)
}
