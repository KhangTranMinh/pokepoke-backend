// Package push shows the Pokémon push topics and their sends.
package push

import (
	"context"
	"embed"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	pushfeature "github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

//go:embed *.html
var files embed.FS

// Topic is a configured push topic.
type Topic struct {
	Name     string
	Interval time.Duration
}

// Source is the send history.
type Source interface {
	LastPushSends(ctx context.Context) (map[string]db.LastPushSend, error)
	PushCountsSince(ctx context.Context, sinceMillis int64) (db.PushCounts, error)
	ListPushSends(ctx context.Context, topic, status string, limit, offset int) ([]db.PushSendRow, int64, error)
}

// Deps is what the page needs.
type Deps struct {
	Source Source
	Jobs   *jobstatus.Registry
	Topics []Topic
}

// Page is the Push page.
type Page struct {
	*sharedui.Screen
	source Source
	jobs   *jobstatus.Registry
	topics []Topic
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("push", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, source: d.Source, jobs: d.Jobs, topics: d.Topics}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathPush, h.getPage)
}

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
	Pager          table.Pager
	PushConfigured bool
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.Clock.Now()
	q := r.URL.Query()
	d := pushData{PushConfigured: len(h.topics) > 0, StatusOptions: []string{db.PushSent, db.PushFailed, db.PushPending}}
	topicNames := make([]string, len(h.topics))
	for i, t := range h.topics {
		topicNames[i] = t.Name
	}
	d.TopicOptions = topicNames
	d.Topic = table.OneOf(q.Get("topic"), topicNames...)
	d.Status = table.OneOf(q.Get("status"), d.StatusOptions...)

	var errs []string
	last, err := h.source.LastPushSends(ctx)
	if err != nil {
		h.LoadErr(r, "last push sends", err, &errs)
	}
	jobs := map[string]jobstatus.Job{}
	for _, j := range h.jobs.Snapshot() {
		jobs[j.Name] = j
	}
	for _, t := range h.topics {
		j := jobs[pushfeature.JobName(t.Name)]
		row := topicRow{Name: t.Name, Interval: t.Interval, Next: j.NextRun, Job: j}
		if l, ok := last[t.Name]; ok {
			row.LastSlot, row.LastOK = l.SlotAt, l.Status
		}
		d.Topics = append(d.Topics, row)
	}
	if pc, err := h.source.PushCountsSince(ctx, now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		h.LoadErr(r, "push counts", err, &errs)
	} else {
		d.Sent7d, d.Failed7d, d.Pending7d = pc.Sent, pc.Failed, pc.Pending
	}
	d.SuccessRate = successRate(d.Sent7d, d.Failed7d)
	pg := table.PageParam(r)
	rows, total, err := h.source.ListPushSends(ctx, d.Topic, d.Status, table.PageSize, (pg-1)*table.PageSize)
	if err != nil {
		h.LoadErr(r, "push sends", err, &errs)
	}
	d.Rows = rows
	fq := url.Values{}
	if d.Topic != "" {
		fq.Set("topic", d.Topic)
	}
	if d.Status != "" {
		fq.Set("status", d.Status)
	}
	d.Pager = table.NewPager(menu.PathPush, fq, pg, total)
	h.Render(w, r, http.StatusOK, h.WithErrors(h.View(r, "push", d), errs))
}

// successRate is sent / (sent + failed), rounded down so that any failure shows
// below 100%; "-" when nothing finished.
func successRate(sent, failed int64) string {
	if sent+failed == 0 {
		return "-"
	}
	return fmt.Sprintf("%d%%", sent*100/(sent+failed))
}
