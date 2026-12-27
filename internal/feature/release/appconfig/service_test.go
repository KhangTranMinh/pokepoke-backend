package appconfig

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

var testNow = fixedClock(time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC))

func openDB(t *testing.T, path string) *db.DB {
	t.Helper()
	d, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return d
}

func newService(t *testing.T, store Store) (*Service, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	s, err := NewService(t.Context(), store, testNow, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s, logs
}

func TestService_NoRowsMeansNoMinimum(t *testing.T) {
	s, _ := newService(t, openDB(t, filepath.Join(t.TempDir(), "t.db")))
	if s.Policy() != (Policy{}) {
		t.Fatalf("policy = %+v", s.Policy())
	}
	info, _ := s.Policy().Info(IOS)
	if info.MinVersion != NoMinimum || info.LatestVersion != nil || info.UpdateURL != nil {
		t.Errorf("info = %+v", info)
	}
}

func TestService_SaveTakesEffectAtOnceRecordsHistoryAndSurvivesARestart(t *testing.T) {
	d := openDB(t, filepath.Join(t.TempDir(), "t.db"))
	s, logs := newService(t, d)
	h, _ := testHandler(s)
	if w := serve(h, "/v1/me", Android, "1.0.0"); w.Code == http.StatusUpgradeRequired {
		t.Fatal("blocked before any rule exists")
	}

	first := Settings{MinVersion: "1.6.0", LatestVersion: "1.7.0", UpdateURL: storeURL}
	if changed, err := s.Save(t.Context(), Android, first, "admin", "req-1"); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	// Same handler, no restart: both the gate and the config endpoint follow.
	if w := serve(h, "/v1/me", Android, "1.0.0"); w.Code != http.StatusUpgradeRequired || !strings.Contains(w.Body.String(), `"minVersion":"1.6.0"`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if w := serve(h, "/v1/app-config?platform=android", "", ""); !strings.Contains(w.Body.String(), `"latestVersion":"1.7.0"`) {
		t.Errorf("app-config = %s", w.Body)
	}
	for _, want := range []string{`"app config saved"`, `"actor":"admin"`, `"requestId":"req-1"`, `"oldMinVersion":"0.0.0"`, `"minVersion":"1.6.0"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log misses %s: %s", want, logs)
		}
	}

	// Saving the same values again writes nothing.
	if changed, err := s.Save(t.Context(), Android, first, "admin", "req-2"); err != nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if changed, err := s.Save(t.Context(), Android, Settings{MinVersion: "1.7.0"}, "admin", "req-3"); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}

	hist, err := s.History(t.Context(), 10)
	if err != nil || len(hist) != 2 {
		t.Fatalf("history = %+v err=%v", hist, err)
	}
	want := db.AppConfigChange{
		Platform: Android, Old: db.AppValues(first), New: db.AppValues{MinVersion: "1.7.0"},
		ChangedAt: testNow.Now().UnixMilli(), ChangedBy: "admin", RequestID: "req-3",
	}
	if hist[0] != want {
		t.Errorf("newest = %+v, want %+v", hist[0], want)
	}
	if hist, _ := s.History(t.Context(), 1); len(hist) != 1 {
		t.Errorf("limit ignored: %d", len(hist))
	}

	again, _ := newService(t, d)
	if got := again.Policy(); got != (Policy{Android: Settings{MinVersion: "1.7.0"}}) {
		t.Errorf("reloaded = %+v", got)
	}
}

func TestValidate_Table(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("a", maxURLLen)
	cases := []struct {
		name string
		in   Settings
		bad  []string // rejected fields
	}{
		{"all set", Settings{"1.6.0", "1.7.0", storeURL}, nil},
		{"minimum only", Settings{MinVersion: "0.0.0"}, nil},
		{"minimum equals latest", Settings{MinVersion: "1.6.0", LatestVersion: "1.6.0"}, nil},
		{"empty minimum", Settings{}, []string{FieldMin}},
		{"short minimum", Settings{MinVersion: "1.6"}, []string{FieldMin}},
		{"suffix", Settings{MinVersion: "1.6.0-beta"}, []string{FieldMin}},
		{"leading zero", Settings{MinVersion: "1.6.0", LatestVersion: "01.6.0"}, []string{FieldLatest}},
		{"v prefix", Settings{MinVersion: "1.6.0", LatestVersion: "v1.7.0"}, []string{FieldLatest}},
		{"minimum above latest", Settings{MinVersion: "1.10.0", LatestVersion: "1.9.0"}, []string{FieldMin}},
		{"http", Settings{MinVersion: "1.0.0", UpdateURL: "http://example.com"}, []string{FieldURL}},
		{"relative", Settings{MinVersion: "1.0.0", UpdateURL: "example.com/app"}, []string{FieldURL}},
		{"no host", Settings{MinVersion: "1.0.0", UpdateURL: "https:///app"}, []string{FieldURL}},
		{"space", Settings{MinVersion: "1.0.0", UpdateURL: "https://example.com/a b"}, []string{FieldURL}},
		{"too long", Settings{MinVersion: "1.0.0", UpdateURL: long}, []string{FieldURL}},
		{"everything", Settings{"x", "y", "z"}, []string{FieldMin, FieldLatest, FieldURL}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Validate(c.in)
			var invalid ValidationError
			if errors.As(err, &invalid) != (len(c.bad) > 0) || len(invalid) != len(c.bad) {
				t.Fatalf("err = %v, want fields %v", err, c.bad)
			}
			for _, f := range c.bad {
				if invalid[f] == "" || !strings.Contains(err.Error(), f+": ") {
					t.Errorf("no message for %s in %v", f, err)
				}
			}
		})
	}
}

func TestService_SaveRejectsBadInput(t *testing.T) {
	s, _ := newService(t, openDB(t, filepath.Join(t.TempDir(), "t.db")))
	if _, err := s.Save(t.Context(), "web", Settings{MinVersion: "1.0.0"}, "admin", "r"); err == nil {
		t.Error("unknown platform accepted")
	}
	var invalid ValidationError
	if _, err := s.Save(t.Context(), IOS, Settings{MinVersion: "nope"}, "admin", "r"); !errors.As(err, &invalid) {
		t.Errorf("err = %v", err)
	}
	if hist, _ := s.History(t.Context(), 10); len(hist) != 0 {
		t.Errorf("history = %+v", hist)
	}
}

func TestService_DatabaseFailureKeepsTheRulesInEffect(t *testing.T) {
	d := openDB(t, filepath.Join(t.TempDir(), "t.db"))
	s, _ := newService(t, d)
	if _, err := s.Save(t.Context(), IOS, Settings{MinVersion: "1.0.0"}, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(t.Context(), IOS, Settings{MinVersion: "2.0.0"}, "admin", "r"); err == nil {
		t.Error("save on a closed database succeeded")
	}
	if s.Policy().IOS.MinVersion != "1.0.0" {
		t.Errorf("policy = %+v", s.Policy())
	}
	if _, err := s.History(t.Context(), 1); err == nil {
		t.Error("history on a closed database succeeded")
	}
	if _, err := NewService(context.Background(), d, testNow, slog.Default()); err == nil {
		t.Error("loading from a closed database succeeded")
	}
}
