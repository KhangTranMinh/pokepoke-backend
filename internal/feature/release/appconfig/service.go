package appconfig

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// maxURLLen bounds the update URL.
const maxURLLen = 512

// Field names of a ValidationError.
const (
	FieldMin    = "min"
	FieldLatest = "latest"
	FieldURL    = "url"
)

// ValidationError holds one message per rejected field.
type ValidationError map[string]string

func (e ValidationError) Error() string {
	parts := make([]string, 0, len(e))
	for _, f := range []string{FieldMin, FieldLatest, FieldURL} {
		if m, ok := e[f]; ok {
			parts = append(parts, f+": "+m)
		}
	}
	return "invalid app config: " + strings.Join(parts, "; ")
}

// Validate checks the values of one platform; the error is a ValidationError.
// The minimum is required, the rest optional.
func Validate(s Settings) error {
	errs := ValidationError{}
	// Only the plain triple: a suffix would be ignored when comparing.
	strict := func(raw string) (Version, bool) {
		v, ok := ParseVersion(raw)
		return v, ok && v.String() == raw
	}
	floor, floorOK := strict(s.MinVersion)
	if !floorOK {
		errs[FieldMin] = "must be MAJOR.MINOR.PATCH, e.g. 1.6.0 (0.0.0 refuses no build)"
	}
	if s.LatestVersion != "" {
		switch latest, ok := strict(s.LatestVersion); {
		case !ok:
			errs[FieldLatest] = "must be MAJOR.MINOR.PATCH, e.g. 1.7.0, or empty"
		case floorOK && floor.Compare(latest) > 0:
			errs[FieldMin] = "must not be above the latest version: no released app could satisfy it"
		}
	}
	if s.UpdateURL != "" {
		u, err := url.Parse(s.UpdateURL)
		if len(s.UpdateURL) > maxURLLen || strings.ContainsAny(s.UpdateURL, " \t\r\n") || err != nil || u.Scheme != "https" || u.Host == "" {
			errs[FieldURL] = fmt.Sprintf("must be an https:// URL of at most %d characters, or empty", maxURLLen)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Store keeps the rules and their history (implemented by *db.DB).
type Store interface {
	AppConfig(ctx context.Context) (map[string]db.AppValues, error)
	SaveAppConfig(ctx context.Context, c db.AppConfigChange) (db.AppConfigChange, bool, error)
	AppConfigHistory(ctx context.Context, limit int) ([]db.AppConfigChange, error)
	InstallationBreakdown(ctx context.Context, now time.Time) ([]db.BreakdownRow, error)
}

// Service holds the rules in memory: they are read on every request. Save is
// the only writer and there is one process per environment, so the snapshot is
// loaded once and replaced after each save (no periodic reload).
//
// Luật được đọc ở MỌI request nên giữ trong RAM. Lưu xong DB thì thay luôn bản trong RAM, không cần restart.
type Service struct {
	store Store
	clk   clock.Clock
	log   *slog.Logger

	mu     sync.Mutex // serialises Save, so the snapshot follows the database
	policy atomic.Pointer[Policy]
}

// NewService loads the stored rules.
func NewService(ctx context.Context, store Store, clk clock.Clock, log *slog.Logger) (*Service, error) {
	rows, err := store.AppConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load app config: %w", err)
	}
	var p Policy
	for platform, v := range rows {
		// Settings(v) ép kiểu trực tiếp giữa hai struct có cùng các trường.
		p = p.with(platform, Settings(v))
	}
	s := &Service{store: store, clk: clk, log: log}
	s.policy.Store(&p)
	return s, nil
}

// Policy returns the current rules.
func (s *Service) Policy() Policy { return *s.policy.Load() }

// Save validates and stores the rules of platform, records the change and puts
// it in effect. It reports false when the values were already in effect.
func (s *Service) Save(ctx context.Context, platform string, v Settings, actor, requestID string) (bool, error) {
	if _, ok := s.Policy().settings(platform); !ok {
		return false, fmt.Errorf("save app config: unknown platform %q", platform)
	}
	if err := Validate(v); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, changed, err := s.store.SaveAppConfig(ctx, db.AppConfigChange{
		Platform: platform, New: db.AppValues(v),
		ChangedAt: s.clk.Now().UnixMilli(), ChangedBy: actor, RequestID: requestID,
	})
	if err != nil {
		return false, fmt.Errorf("save app config: %w", err)
	}
	if !changed {
		return false, nil
	}
	p := s.Policy().with(platform, v)
	s.policy.Store(&p)
	s.log.LogAttrs(ctx, slog.LevelInfo, "app config saved",
		slog.String("requestId", requestID),
		slog.String("actor", actor),
		slog.String("platform", platform),
		slog.String("oldMinVersion", c.Old.MinVersion), slog.String("minVersion", c.New.MinVersion),
		slog.String("oldLatestVersion", c.Old.LatestVersion), slog.String("latestVersion", c.New.LatestVersion),
		slog.String("oldUpdateUrl", c.Old.UpdateURL), slog.String("updateUrl", c.New.UpdateURL),
	)
	return true, nil
}

// History returns the newest limit changes of both platforms.
func (s *Service) History(ctx context.Context, limit int) ([]db.AppConfigChange, error) {
	h, err := s.store.AppConfigHistory(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("app config history: %w", err)
	}
	return h, nil
}
