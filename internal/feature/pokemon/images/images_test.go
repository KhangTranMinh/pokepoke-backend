package images

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, x%h, color.NRGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func dims(t *testing.T, data []byte) (int, int) {
	t.Helper()
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return c.Width, c.Height
}

func TestThumbnail(t *testing.T) {
	for _, tc := range []struct{ w, h, ww, hh int }{
		{475, 475, 256, 256}, {512, 256, 256, 128}, {100, 400, 64, 256}, {100, 80, 100, 80},
	} {
		th, err := Thumbnail(pngBytes(t, tc.w, tc.h))
		if err != nil {
			t.Fatal(err)
		}
		if w, h := dims(t, th); w != tc.ww || h != tc.hh {
			t.Errorf("%dx%d -> %dx%d, want %dx%d", tc.w, tc.h, w, h, tc.ww, tc.hh)
		}
	}
	if _, err := Thumbnail([]byte("not a png")); err == nil {
		t.Error("garbage must fail")
	}
}

func TestStore_PlaceholderAndAtomicSaveWithPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "images")
	s := Store{Dir: dir}
	if err := s.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsurePlaceholder(); err != nil { // idempotent
		t.Fatal(err)
	}
	p, err := os.ReadFile(filepath.Join(dir, "placeholder.png"))
	if err != nil || !bytes.Equal(p, placeholderPNG) {
		t.Fatal("placeholder not written")
	}
	if err := s.Save(7, []byte("art"), []byte("thumb")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"artwork/7.png", "thumb/7.png", "placeholder.png"} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v %v", f, st, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "artwork"))
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
	if err := (Store{Dir: filepath.Join(dir, "placeholder.png")}).Save(1, nil, nil); err == nil {
		t.Error("save into an impossible dir must fail")
	}
}

func TestPlaceholderIsValidPNG(t *testing.T) {
	if w, h := dims(t, placeholderPNG); w != 256 || h != 256 {
		t.Fatalf("%dx%d", w, h)
	}
}

func TestHTTPSource(t *testing.T) {
	art := pngBytes(t, 10, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1.png":
			if r.Header.Get("User-Agent") != "ua" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write(art)
		case "/2.png":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	s := HTTPSource{BaseURL: srv.URL, UA: "ua"}
	got, err := s.Fetch(t.Context(), 1)
	if err != nil || !bytes.Equal(got, art) {
		t.Fatalf("%v", err)
	}
	if _, err := s.Fetch(t.Context(), 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	if _, err := s.Fetch(t.Context(), 3); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("503: %v", err)
	}
	srv.Close()
	if _, err := s.Fetch(t.Context(), 1); err == nil {
		t.Fatal("network error expected")
	}
}

// --- job ---

type fakeRepo struct {
	mu     sync.Mutex
	ids    []int64
	status map[int64]string
	order  []int64
}

func newRepo(ids ...int64) *fakeRepo {
	r := &fakeRepo{ids: ids, status: map[int64]string{}}
	for _, id := range ids {
		r.status[id] = StatusPending
	}
	return r
}

func (r *fakeRepo) PendingImageIDs(_ context.Context, limit int) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []int64
	for _, id := range r.ids {
		if r.status[id] == StatusPending && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}

func (r *fakeRepo) SetImageStatus(_ context.Context, id int64, st string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status[id] = st
	r.order = append(r.order, id)
	return nil
}

func (r *fakeRepo) get(id int64) string { r.mu.Lock(); defer r.mu.Unlock(); return r.status[id] }

type fakeSource struct {
	art      []byte
	notFound map[int64]bool
	fail     map[int64]bool
	calls    atomic.Int32
	cur, max atomic.Int32
	gate     chan struct{}
	mu       sync.Mutex
	order    []int64
}

func (s *fakeSource) Fetch(ctx context.Context, id int64) ([]byte, error) {
	s.calls.Add(1)
	c := s.cur.Add(1)
	defer s.cur.Add(-1)
	for {
		m := s.max.Load()
		if c <= m || s.max.CompareAndSwap(m, c) {
			break
		}
	}
	s.mu.Lock()
	s.order = append(s.order, id)
	s.mu.Unlock()
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	switch {
	case s.notFound[id]:
		return nil, ErrNotFound
	case s.fail[id]:
		return nil, errors.New("network down")
	}
	return s.art, nil
}

type memFiles struct {
	mu    sync.Mutex
	saved map[int64][2][]byte
}

func (f *memFiles) Save(id int64, a, th []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saved == nil {
		f.saved = map[int64][2][]byte{}
	}
	f.saved[id] = [2][]byte{a, th}
	return nil
}

func TestJob_CachedMissingAndPendingOnNetworkError(t *testing.T) {
	repo := newRepo(1, 2, 3)
	src := &fakeSource{art: pngBytes(t, 475, 475), notFound: map[int64]bool{2: true}, fail: map[int64]bool{3: true}}
	files := &memFiles{}
	j := &DownloadJob{Repo: repo, Source: src, Files: files, Workers: 1, Log: quiet}
	res, err := j.RunOnce(t.Context())
	if err != nil || res != (Result{Cached: 1, Missing: 1, Failed: 1}) {
		t.Fatalf("%+v %v", res, err)
	}
	if repo.get(1) != StatusCached || repo.get(2) != StatusMissing || repo.get(3) != StatusPending {
		t.Fatalf("%v", repo.status)
	}
	if w, h := dims(t, files.saved[1][1]); w != 256 || h != 256 {
		t.Fatalf("thumb %dx%d", w, h)
	}
	if w, _ := dims(t, files.saved[1][0]); w != 475 {
		t.Fatal("artwork must be stored untouched")
	}
	// Source recovers: the next pass picks up only the pending one.
	src.fail = nil
	if res, _ = j.RunOnce(t.Context()); res.Cached != 1 || repo.get(3) != StatusCached {
		t.Fatalf("%+v", res)
	}
}

func TestJob_DownloadsInPositionOrderWithBoundedConcurrency(t *testing.T) {
	var ids []int64
	for i := int64(50); i > 40; i-- { // position order, not id order
		ids = append(ids, i)
	}
	repo := newRepo(ids...)
	src := &fakeSource{art: pngBytes(t, 8, 8)}
	j := &DownloadJob{Repo: repo, Source: src, Files: &memFiles{}, Workers: 1, Log: quiet}
	if _, err := j.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, id := range src.order {
		if id != ids[i] {
			t.Fatalf("order %v want %v", src.order, ids)
		}
	}
	repo = newRepo(ids...)
	src = &fakeSource{art: pngBytes(t, 8, 8)}
	j = &DownloadJob{Repo: repo, Source: src, Files: &memFiles{}, Log: quiet} // default workers
	if _, err := j.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m := src.max.Load(); m > DefaultWorkers {
		t.Fatalf("concurrency %d", m)
	}
}

func TestJob_AbortsPassAfterRepeatedFailures(t *testing.T) {
	var ids []int64
	fail := map[int64]bool{}
	for i := int64(1); i <= 50; i++ {
		ids = append(ids, i)
		fail[i] = true
	}
	src := &fakeSource{fail: fail}
	j := &DownloadJob{Repo: newRepo(ids...), Source: src, Files: &memFiles{}, Workers: 1, Log: quiet}
	res, _ := j.RunOnce(t.Context())
	if res.Failed < maxConsecutiveFailures || res.Failed > maxConsecutiveFailures+1 || res.Cached != 0 { // one id may already be handed to the worker
		t.Fatalf("%+v", res)
	}
}

func TestJob_BadArtworkStaysPending(t *testing.T) {
	repo := newRepo(1)
	j := &DownloadJob{Repo: repo, Source: &fakeSource{art: []byte("garbage")}, Files: &memFiles{}, Log: quiet}
	res, _ := j.RunOnce(t.Context())
	if res.Failed != 1 || repo.get(1) != StatusPending {
		t.Fatalf("%+v", res)
	}
}

func TestJob_RunLoopsAndStopsOnCancel(t *testing.T) {
	repo := newRepo(1, 2)
	src := &fakeSource{art: pngBytes(t, 8, 8)}
	j := &DownloadJob{Repo: repo, Source: src, Files: &memFiles{}, Idle: 5 * time.Millisecond, Retry: 5 * time.Millisecond, Log: quiet}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); j.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for repo.get(1) != StatusCached || repo.get(2) != StatusCached {
		if time.Now().After(deadline) {
			t.Fatal("not cached")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A new pending id (added by a later sync) is picked up while idle.
	repo.mu.Lock()
	repo.ids = append(repo.ids, 3)
	repo.status[3] = StatusPending
	repo.mu.Unlock()
	for repo.get(3) != StatusCached {
		if time.Now().After(deadline) {
			t.Fatal("late id not cached")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not stop")
	}
}

func TestJob_RunRetriesAfterFailuresAndStopsDuringDownload(t *testing.T) {
	repo := newRepo(1)
	src := &fakeSource{fail: map[int64]bool{1: true}}
	j := &DownloadJob{Repo: repo, Source: src, Files: &memFiles{}, Idle: time.Hour, Retry: 5 * time.Millisecond, Log: quiet}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); j.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for src.calls.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("no retry")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	// Cancel while a download is blocked.
	src2 := &fakeSource{gate: make(chan struct{})}
	j2 := &DownloadJob{Repo: newRepo(1, 2), Source: src2, Files: &memFiles{}, Log: quiet}
	ctx2, cancel2 := context.WithCancel(t.Context())
	done2 := make(chan struct{})
	go func() { defer close(done2); j2.Run(ctx2) }()
	for src2.calls.Load() < 1 {
		time.Sleep(time.Millisecond)
	}
	cancel2()
	select {
	case <-done2:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not stop during download")
	}
}

func TestHandler_ServesOnlyKnownFilesWithImmutableCache(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	_ = s.EnsurePlaceholder()
	_ = s.Save(5, []byte("A"), []byte("T"))
	_ = s.SaveSilhouette("0123456789abcdef.png", []byte("S"))
	_ = os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("x"), 0o644)
	mux := http.NewServeMux()
	Register(mux, dir)
	for path, want := range map[string]int{
		"/images/placeholder.png": 200, "/images/artwork/5.png": 200, "/images/thumb/5.png": 200, "/images/quiz/0123456789abcdef.png": 200,
		"/images/quiz/1.png": 404, "/images/quiz/": 404,
		"/images/artwork/6.png": 404, "/images/secret.txt": 404, "/images/artwork/": 404,
		"/images/artwork/../secret.txt": 404, "/images/": 404,
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if redirect := rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusTemporaryRedirect; rec.Code != want && !(redirect && want == http.StatusNotFound) { //nolint:staticcheck // clearer as written
			t.Errorf("%s: %d want %d", path, rec.Code, want)
		}
		if rec.Code == 200 && rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("%s: cache %q", path, rec.Header().Get("Cache-Control"))
		}
	}
}

type statusClock struct{}

func (statusClock) Now() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }

func TestJob_ReportsPassesToStatus(t *testing.T) {
	reg := jobstatus.NewRegistry(statusClock{})
	repo := newRepo(1, 2)
	src := &fakeSource{art: pngBytes(t, 100, 100), fail: map[int64]bool{2: true}}
	j := &DownloadJob{Repo: repo, Source: src, Files: &memFiles{}, Workers: 1, Idle: time.Hour, Retry: time.Hour, Log: quiet, Status: reg}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); j.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := reg.Snapshot(); len(s) == 1 && s[0].Runs >= 1 && s[0].LastError != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pass not reported: %+v", reg.Snapshot())
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
	s := reg.Snapshot()[0]
	if s.Name != JobName || !strings.Contains(s.LastError, "1 images failed") || s.NextRun.IsZero() {
		t.Fatalf("job = %+v", s)
	}
}
