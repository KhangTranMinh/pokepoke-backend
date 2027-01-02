// Package campaign sends the CRM messages of docs/design.md §13.8 (idea-crm.md §5,
// §6): campaigns that enter users, decide who gets a message and hand it to the
// app as an in-app message, a push, or both (docs/api.md §21).
package campaign

// Đọc theo thứ tự: definition.go (một chiến dịch gồm gì) → service_enroll.go (ai đủ điều kiện) → service_decide.go
// (gửi, đối chứng hay chặn) → enroll_job.go → service_inbox.go + http.go (app lấy tin) → http_middleware.go +
// service_pending.go (header X-InApp-Pending).
// Push: push_job.go → service_push_rules.go (giờ yên lặng, giới hạn) → service_push_send.go (gọi FCM, ghi kết quả);
// service_push_opened.go.
// Phần /admin gọi: service_list.go, service_save.go, service_status.go (chạy, tạm dừng, kết thúc); service_stop.go: dừng
// khẩn cấp; service_preview.go, service_test_send.go: xem trước, gửi thử; service_report.go: báo cáo.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Kinds of campaign.
const (
	KindOnce      = "once"
	KindBehaviour = "behaviour"
)

// Statuses of a campaign.
const (
	StatusDraft   = "draft"
	StatusRunning = "running"
	StatusPaused  = "paused"
	StatusEnded   = "ended"
)

// Categories and templates of a message (api.md §21.1).
const (
	CategoryPromotion = "promotion"
	CategoryService   = "service"

	TemplatePopup  = "popup"
	TemplateBanner = "banner"
)

// States of an entry.
const (
	StateWaiting = "waiting"
	StateSent    = "sent"
	StateControl = "control"
	StateBlocked = "blocked"
)

// Reasons of a blocked entry (and of a cancelled message).
const (
	ReasonExpired        = "expired"
	ReasonUser           = "user"       // not a real account
	ReasonSegment        = "segment"    // no longer in the segment
	ReasonGoal           = "goal"       // already did the goal step
	ReasonPreference     = "preference" // promotions switched off
	ReasonSuperseded     = "superseded" // the trigger happened again: the newest one counts
	ReasonAlreadyWaiting = "already_waiting"
	ReasonEnded          = "ended"
	ReasonStopped        = "stopped"

	// Push only (of a message; no_device also of a push-only entry).
	ReasonNoDevice   = "no_device"       // no Android device that can be reached
	ReasonFrequency  = "frequency_limit" // 2 a day, 5 a week
	ReasonQuietHours = "quiet_hours"     // it would expire before 08:00
	ReasonSeenInApp  = "seen_inapp"      // the in-app one reached the user first
	ReasonOpenedPush = "opened_push"     // of the in-app one
)

const (
	channelInApp = "inapp"
	channelPush  = "push"

	sendQueued = "queued" // campaign_messages.send_state of a push not tried yet
	// MaxCampaigns is the most campaigns that can exist.
	MaxCampaigns = 200
)

// Errors of the service.
var (
	ErrNotFound       = errors.New("campaign: not found")
	ErrNameTaken      = errors.New("campaign: another campaign has this name")
	ErrStale          = errors.New("campaign: changed since the form was opened")
	ErrTooMany        = errors.New("campaign: too many campaigns")
	ErrStatus         = errors.New("campaign: not possible in this status")
	ErrTooLate        = errors.New("campaign: the send time and the expiry have passed")
	ErrStopped        = errors.New("campaign: the emergency stop is on")
	ErrNotTestAccount = errors.New("campaign: not a test account")
	ErrUnknownUser    = errors.New("campaign: unknown user")
	ErrNoDevice       = errors.New("campaign: no device to push to")
	ErrChannel        = errors.New("campaign: the campaign has no such channel")
)

// Store is the persistence of the package (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	Reading() *sqlc.Queries
	CampaignReport(ctx context.Context, q db.CampaignReportQuery) ([]db.CampaignReportRow, error)
}

// Segments says who is in a segment (implemented by *segment.Service).
type Segments interface {
	Get(ctx context.Context, id int64) (segment.Segment, error)
	Members(ctx context.Context, d segment.Definition, at time.Time, after string, limit int) ([]db.SegmentMember, error)
	IsMember(ctx context.Context, d segment.Definition, userID string) (bool, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// Service keeps campaigns and delivers their messages.
type Service struct {
	store    Store
	segments Segments
	recorder Recorder
	clk      clock.Clock
	log      *slog.Logger
	pending  pending
}

// NewService builds the service and loads who has a message waiting.
func NewService(ctx context.Context, store Store, segments Segments, recorder Recorder, clk clock.Clock, log *slog.Logger) (*Service, error) {
	s := &Service{store: store, segments: segments, recorder: recorder, clk: clk, log: log}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func millis(t time.Time) int64 { return t.UnixMilli() }

func boolToInt(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

func fromMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
