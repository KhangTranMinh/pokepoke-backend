package flags

// Lịch sử thay đổi đọc được: chỉ nói cái gì đã đổi, bằng chữ của form. Dòng cũ lưu trong DB là một
// chuỗi (platform/db/flags.go); ở đây đọc ngược lại, không đổi cách lưu.

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// anyVersion is how the form calls the minimum version 0.0.0.
const anyVersion = "any version"

// stored is the shape of db.FlagValues.String.
var stored = regexp.MustCompile(`^on=(yes|no) android=(yes|no) \(min ([^()]*)\) ios=(yes|no) \(min ([^()]*)\) rollout=(\d{1,3})%$`)

// parseValues reads the settings of a history line; false = not that shape.
func parseValues(s string) (db.FlagValues, bool) {
	m := stored.FindStringSubmatch(s)
	if m == nil {
		return db.FlagValues{}, false
	}
	percent, err := strconv.Atoi(m[6])
	if err != nil {
		return db.FlagValues{}, false
	}
	return db.FlagValues{Enabled: m[1] == "yes", Android: m[2] == "yes", MinAndroid: m[3],
		IOS: m[4] == "yes", MinIOS: m[5], Percent: percent}, true
}

func version(v string) string {
	if v == "0.0.0" {
		return anyVersion
	}
	return v
}

// changedValues is one line per setting that differs, in the words of the form.
func changedValues(old, v db.FlagValues) []widget.Change {
	var out []widget.Change
	for _, c := range []widget.Change{
		{Name: "Feature", Old: onOff(old.Enabled), New: onOff(v.Enabled)},
		{Name: "Android", Old: onOff(old.Android), New: onOff(v.Android)},
		{Name: "Android minimum version", Old: version(old.MinAndroid), New: version(v.MinAndroid)},
		{Name: "iOS", Old: onOff(old.IOS), New: onOff(v.IOS)},
		{Name: "iOS minimum version", Old: version(old.MinIOS), New: version(v.MinIOS)},
		{Name: "Rollout", Old: strconv.Itoa(old.Percent) + "%", New: strconv.Itoa(v.Percent) + "%"},
	} {
		if c.Old != c.New {
			out = append(out, c)
		}
	}
	return out
}

// firstSetup says in one line what the first save of a flag chose.
func firstSetup(v db.FlagValues) string {
	var names []string
	minimum := false
	for _, p := range []struct {
		name, min string
		on        bool
	}{{"Android", v.MinAndroid, v.Android}, {"iOS", v.MinIOS, v.IOS}} {
		if !p.on {
			continue
		}
		name := p.name
		if p.min != "0.0.0" {
			name, minimum = name+" from "+p.min, true
		}
		names = append(names, name)
	}
	platforms := strings.Join(names, " and ")
	switch {
	case len(names) == 0:
		platforms = "no platform"
	case !minimum:
		platforms += ", " + anyVersion
	}
	return "First set up: " + onOff(v.Enabled) + ", " + platforms + ", rollout " + strconv.Itoa(v.Percent) + "%"
}

// allSettings is the full state, for the folded part of a history line.
func allSettings(v db.FlagValues) []form.Field {
	platform := func(on bool, from string) string { return onOff(on) + ", " + version(from) }
	return []form.Field{
		{Name: "Feature", Value: onOff(v.Enabled)},
		{Name: "Android", Value: platform(v.Android, v.MinAndroid)},
		{Name: "iOS", Value: platform(v.IOS, v.MinIOS)},
		{Name: "Rollout", Value: strconv.Itoa(v.Percent) + "%"},
	}
}

// historyRowsOf turns entries (newest first) into the rows of the table. The
// first save of a flag is the change from the default that no older change of
// the same flag precedes.
func historyRowsOf(entries []db.FlagHistoryEntry) []flagHistoryRow {
	rows := make([]flagHistoryRow, len(entries))
	seen := map[string]bool{}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		row := flagHistoryRow{At: format.MsTime(e.ChangedAt), Key: e.Key, Who: e.ChangedBy}
		if e.Action != db.FlagUpdated {
			row.UserAction = "Added"
			if e.Action == db.FlagUserRemoved {
				row.UserAction = "Removed"
			}
			if e.UserEmail != "" {
				row.User = format.MaskEmail(e.UserEmail)
			}
			rows[i] = row
			continue
		}
		old, oldOK := parseValues(e.Old)
		v, newOK := parseValues(e.New)
		switch {
		case !oldOK || !newOK:
			row.Raw = e.Old + " → " + e.New
		case old == db.DefaultFlagValues && !seen[e.Key]:
			row.First = firstSetup(v)
			row.All = allSettings(v)
		default:
			row.Changes, row.All = changedValues(old, v), allSettings(v)
		}
		seen[e.Key] = true
		rows[i] = row
	}
	return rows
}
