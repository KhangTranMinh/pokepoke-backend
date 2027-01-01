// Package overview is the first page: the state of the server.
package overview

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"os"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
)

//go:embed *.html
var files embed.FS

// Catalog is the state of the Pokémon data (implemented by *pokemon.Service).
type Catalog interface {
	Synced(ctx context.Context) (bool, error)
	Stats(ctx context.Context) (db.CatalogStats, error)
}

// Devices counts the installations (implemented by *heartbeat.Service).
type Devices interface {
	CountActive(ctx context.Context, d time.Duration) (int64, error)
}

// Pushes counts the sends (implemented by *push.History).
type Pushes interface {
	Counts(ctx context.Context, d time.Duration) (db.PushCounts, error)
}

// Apps is the app version gate as the page reads it.
type Apps interface {
	Policy() appconfig.Policy
}

// Machine reads the host (implemented by machine.Reader).
type Machine interface {
	Read() machine.Info
}

var platforms = []string{appconfig.Android, appconfig.IOS}

// Deps is what the page needs.
type Deps struct {
	Catalog   Catalog
	Devices   Devices
	Pushes    Pushes
	Apps      Apps
	Machine   Machine
	Jobs      *jobstatus.Registry
	StartedAt time.Time
	DBPath    string
}

// Page is the Overview page.
type Page struct {
	*sharedui.Screen
	catalog   Catalog
	devices   Devices
	pushes    Pushes
	apps      Apps
	machine   Machine
	jobs      *jobstatus.Registry
	startedAt time.Time
	dbPath    string
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("overview", files, sharedui.Options{Columns: Columns(), Funcs: template.FuncMap{"job": jobHelp}})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, catalog: d.Catalog, devices: d.Devices, pushes: d.Pushes, apps: d.Apps, machine: d.Machine, jobs: d.Jobs, startedAt: d.StartedAt, dbPath: d.DBPath}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathOverview, h.getPage)
}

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

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.Clock.Now()
	d := overviewData{Env: h.Env, Version: h.Version, StartedAt: h.startedAt, Uptime: now.Sub(h.startedAt), DBSize: h.dbSize(), Jobs: h.jobs.Snapshot(),
		Machine: newMachineData(now, h.machine.Read())}
	policy := h.apps.Policy()
	for _, platform := range platforms {
		info, _ := policy.Info(platform) // both platforms are known
		d.Apps = append(d.Apps, info)
	}
	for _, j := range d.Jobs {
		if j.LastError != "" {
			d.JobErrors++
		}
	}
	var errs []string
	if ok, err := h.catalog.Synced(ctx); err != nil {
		h.LoadErr(r, "readiness", err, &errs)
	} else {
		d.Ready = ok
	}
	if c, err := h.catalog.Stats(ctx); err != nil {
		h.LoadErr(r, "catalog", err, &errs)
	} else {
		d.Catalog = c
	}
	var err error
	if d.Active24h, err = h.devices.CountActive(ctx, 24*time.Hour); err != nil {
		h.LoadErr(r, "devices 24h", err, &errs)
	}
	if d.Active7d, err = h.devices.CountActive(ctx, 7*24*time.Hour); err != nil {
		h.LoadErr(r, "devices 7d", err, &errs)
	}
	if pc, err := h.pushes.Counts(ctx, 24*time.Hour); err != nil {
		h.LoadErr(r, "push counts", err, &errs)
	} else {
		d.PushSent24h, d.PushFailed24h, d.PushPending24h = pc.Sent, pc.Failed, pc.Pending
	}
	p := h.WithErrors(h.View(r, "overview", d), errs)
	p.Refresh = true
	h.Render(w, r, http.StatusOK, p)
}

// dbSize is the size of the database file plus its WAL (-1 when unknown).
func (h *Page) dbSize() int64 {
	if h.dbPath == "" {
		return -1
	}
	st, err := os.Stat(h.dbPath)
	if err != nil {
		return -1
	}
	n := st.Size()
	if w, err := os.Stat(h.dbPath + "-wal"); err == nil {
		n += w.Size()
	}
	return n
}
