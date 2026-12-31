// Package logs shows the newest log lines held in memory.
package logs

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
)

//go:embed *.html
var files embed.FS

// Deps is what the page needs.
type Deps struct {
	Buffer *logbuf.Buffer
}

// Page is the Log page.
type Page struct {
	*sharedui.Screen
	buffer *logbuf.Buffer
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("logs", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, buffer: d.Buffer}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathLogs, h.getPage)
}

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
	Pager     table.Pager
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

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := logsData{
		Level:     table.OneOf(strings.ToUpper(q.Get("level")), "DEBUG", "INFO", "WARN", "ERROR"),
		RequestID: strings.TrimSpace(q.Get("requestId")),
		Query:     strings.TrimSpace(q.Get("q")),
		Levels:    []string{"INFO", "WARN", "ERROR"},
		Held:      h.buffer.Len(),
		Capacity:  logbuf.DefaultCapacity,
	}
	if id, err := strconv.ParseUint(q.Get("id"), 10, 64); err == nil {
		if e, ok := h.buffer.Get(id); ok {
			d.Detail = &logDetail{ID: e.ID, Pretty: prettyJSON(e.JSON)}
		}
	}
	all := h.buffer.Entries(logbuf.Filter{MinLevel: d.Level, RequestID: d.RequestID, Contains: d.Query})
	d.Total = len(all)
	pg := table.PageParam(r)
	lo := min((pg-1)*table.PageSize, len(all))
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
	d.Pager = table.NewPager(menu.PathLogs, fq, pg, int64(len(all)))
	if d.Detail != nil {
		d.Detail.CloseURL = menu.PathLogs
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
	for _, e := range all[lo:min(lo+table.PageSize, len(all))] {
		v := url.Values{}
		for k, vals := range fq {
			v[k] = vals
		}
		if pg > 1 {
			v.Set("page", strconv.Itoa(pg))
		}
		v.Set("id", strconv.FormatUint(e.ID, 10))
		row := logRow{Entry: e, URL: menu.PathLogs + "?" + v.Encode(), Selected: d.Detail != nil && d.Detail.ID == e.ID}
		if e.RequestID != "" {
			row.RequestURL = menu.PathLogs + "?" + url.Values{"requestId": {e.RequestID}}.Encode()
		}
		d.Entries = append(d.Entries, row)
	}
	h.Render(w, r, http.StatusOK, h.View(r, "logs", d))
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
