package main

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// wire builds everything run() builds, without starting a job or a listener.
func wire(t *testing.T, extra map[string]string) (http.Handler, []job) {
	t.Helper()
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	env := map[string]string{
		"ENV": "local", "ADDR": "127.0.0.1:0", "DB_PATH": filepath.Join(t.TempDir(), "test.db"),
		"PUBLIC_IMAGE_BASE_URL": "http://127.0.0.1:8080/images",
		"JWT_SIGNING_KEYS":      "test:" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
	}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	database, err := db.Open(t.Context(), cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := database.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc, err := newServices(t.Context(), cfg, database, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.pokemon.Close)
	dash, err := adminRoutes(cfg, database, svc, monitoring{}, log)
	if err != nil {
		t.Fatal(err)
	}
	// Registering panics when two features claim the same route.
	h := server.NewHandlerWith(log, database, nil, append(featureRoutes(cfg, svc, log), dash...)...)
	return h, backgroundJobs(cfg, database, svc, jobstatus.New(clock.System{}), log)
}

func TestWiring_OptionalPartsFollowConfig(t *testing.T) {
	images := map[string]string{"IMAGE_DIR": t.TempDir(), "SERVE_IMAGES": "true"}
	for name, tc := range map[string]struct {
		env         map[string]string
		jobs, image int
	}{
		"without image dir": {nil, 6, http.StatusNotFound},
		"with image dir":    {images, 9, http.StatusOK},
		"sync disabled":     {map[string]string{"SYNC_ENABLED": "false"}, 5, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			h, jobs := wire(t, tc.env)
			if len(jobs) != tc.jobs {
				t.Errorf("jobs = %d, want %d", len(jobs), tc.jobs)
			}
			for path, want := range map[string]int{
				"/images/placeholder.png": tc.image,
				"/v1/me":                  http.StatusUnauthorized,
				"/v1/app-config":          http.StatusBadRequest,
				"/admin":                  http.StatusNotFound,
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
				if rec.Code != want {
					t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
				}
			}
		})
	}
}

type slowJob struct{ stopped *atomic.Int32 }

func (j slowJob) Run(ctx context.Context) {
	<-ctx.Done()
	time.Sleep(20 * time.Millisecond)
	j.stopped.Add(1)
}

func TestJobGroup_StopWaitsForEveryJob(t *testing.T) {
	var stopped atomic.Int32
	runJobs(t.Context(), []job{slowJob{&stopped}, slowJob{&stopped}, slowJob{&stopped}}).stop()
	if n := stopped.Load(); n != 3 {
		t.Fatalf("stop returned with %d of 3 jobs finished", n)
	}
}
