package quiz

// Giới hạn mỗi ngày: ngày tính theo giờ Việt Nam.

import (
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// DailyLimitError refuses starting one more quiz today.
type DailyLimitError struct{ ResetsAt time.Time }

func (e *DailyLimitError) Error() string { return "quiz: daily limit reached" }

// Daily is the state of today's limit.
type Daily struct {
	Limit    int    `json:"limit"`
	Used     int    `json:"used"`
	ResetsAt string `json:"resetsAt"`
}

// today is the Vietnam date of now and the moment it ends.
func today(now time.Time) (day string, resetsAt time.Time) {
	y, m, d := now.In(clock.Vietnam).Date()
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d), time.Date(y, m, d+1, 0, 0, 0, 0, clock.Vietnam).UTC()
}

func (s *Service) daily(used int, resetsAt time.Time) Daily {
	return Daily{Limit: s.cfg.DailyLimit, Used: used, ResetsAt: text.ISOTime(resetsAt)}
}
