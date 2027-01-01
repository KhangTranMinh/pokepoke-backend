package sharedui

import (
	"html/template"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// funcs are the functions every template can call, ví dụ {{bytes .DBSize}}.
// "cols" is replaced per page with the columns of its tables.
func funcs() template.FuncMap {
	return template.FuncMap{
		"areas":     menu.Areas,
		"area":      menu.AreaOf,
		"title":     menu.Title,
		"money":     menu.MoneyTabs,
		"abs":       format.Abs,
		"inc":       func(i int) int { return i + 1 },
		"when":      format.NewMoment,
		"next":      format.NextMoment,
		"ms":        format.MsTime,
		"vnd":       text.VND,
		"cols":      func(string) []table.Column { return nil },
		"state":     widget.JobPill,
		"push":      widget.PushPill,
		"level":     widget.LevelPill,
		"yesno":     widget.YesNoPill,
		"short":     format.ShortID,
		"steplabel": journey.Label,
		"vntime":    func(t time.Time) string { return format.VNTime(t, "2006-01-02 15:04:05") },
		"vnclock":   func(t time.Time) string { return format.VNTime(t, "15:04:05") },
		"dur":       format.HumanDuration,
		"bytes":     func(n int64) string { return format.Bytes(uint64(max(0, n))) },
		"ubytes":    format.Bytes,
	}
}
