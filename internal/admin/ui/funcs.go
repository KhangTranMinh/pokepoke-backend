package ui

import (
	"html/template"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
)

// funcs are the functions every template can call, ví dụ {{bytes .DBSize}}.
// "cols" is replaced per page with the columns of its tables.
func funcs() template.FuncMap {
	return template.FuncMap{
		"menu":      Navigation,
		"title":     pageTitle,
		"money":     moneyTabs,
		"abs":       absTime,
		"inc":       func(i int) int { return i + 1 },
		"when":      newMoment,
		"next":      nextMoment,
		"ms":        MsTime,
		"vnd":       VND,
		"cols":      func(string) []Column { return nil },
		"state":     JobPill,
		"push":      PushPill,
		"level":     LevelPill,
		"yesno":     YesNoPill,
		"short":     ShortID,
		"steplabel": journey.Label,
		"vntime":    func(t time.Time) string { return VNTime(t, "2006-01-02 15:04:05") },
		"vnclock":   func(t time.Time) string { return VNTime(t, "15:04:05") },
		"dur":       HumanDuration,
		"bytes":     func(n int64) string { return byteSize(uint64(max(0, n))) },
		"ubytes":    byteSize,
	}
}
