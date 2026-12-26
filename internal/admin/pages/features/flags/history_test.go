package flags

import (
	"slices"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// entry is a settings change as the database returns it.
func entry(key string, old, v db.FlagValues) db.FlagHistoryEntry {
	return db.FlagHistoryEntry{Key: key, Action: db.FlagUpdated, Old: old.String(), New: v.String(), ChangedBy: "admin"}
}

// lines are the changes of a row as "Name old → new".
func lines(row flagHistoryRow) []string {
	var out []string
	for _, c := range row.Changes {
		out = append(out, c.Name+" "+c.Old+" → "+c.New)
	}
	return out
}

var live = db.FlagValues{Enabled: true, Android: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "1.6.0"}

func TestHistory_EachSettingChangedAloneIsOneLine(t *testing.T) {
	for want, change := range map[string]func(*db.FlagValues){
		"Feature on → off":                            func(v *db.FlagValues) { v.Enabled = false },
		"Android on → off":                            func(v *db.FlagValues) { v.Android = false },
		"Android minimum version any version → 2.0.0": func(v *db.FlagValues) { v.MinAndroid = "2.0.0" },
		"iOS on → off":                                func(v *db.FlagValues) { v.IOS = false },
		"iOS minimum version 1.6.0 → 1.7.0":           func(v *db.FlagValues) { v.MinIOS = "1.7.0" },
		"Rollout 0% → 100%":                           func(v *db.FlagValues) { v.Percent = 100 },
	} {
		v := live
		change(&v)
		row := historyRowsOf([]db.FlagHistoryEntry{entry("quiz", live, v)})[0]
		if got := lines(row); !slices.Equal(got, []string{want}) || row.First != "" || row.Raw != "" || len(row.All) != 4 {
			t.Errorf("%s: %v %+v", want, got, row)
		}
	}
}

func TestHistory_SeveralSettingsAtOnce(t *testing.T) {
	v := live
	v.Enabled, v.MinIOS, v.Percent = false, "0.0.0", 50
	got := lines(historyRowsOf([]db.FlagHistoryEntry{entry("quiz", live, v)})[0])
	want := []string{"Feature on → off", "iOS minimum version 1.6.0 → any version", "Rollout 0% → 50%"}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestHistory_TheFirstSaveOfAFlagReadsAsSetUp(t *testing.T) {
	for want, v := range map[string]db.FlagValues{
		"First set up: on, Android and iOS, any version, rollout 100%": {Enabled: true, Android: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "0.0.0", Percent: 100},
		"First set up: off, Android from 1.2.0 and iOS, rollout 0%":    {Android: true, IOS: true, MinAndroid: "1.2.0", MinIOS: "0.0.0"},
		"First set up: on, iOS from 1.6.0, rollout 5%":                 {Enabled: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "1.6.0", Percent: 5},
		"First set up: on, no platform, rollout 0%":                    {Enabled: true, MinAndroid: "0.0.0", MinIOS: "0.0.0"},
	} {
		if row := historyRowsOf([]db.FlagHistoryEntry{entry("quiz", db.DefaultFlagValues, v)})[0]; row.First != want || len(row.Changes) != 0 {
			t.Errorf("want %q, got %+v", want, row)
		}
	}
}

func TestHistory_AReturnFromTheDefaultsIsNotAFirstSave(t *testing.T) {
	on := db.DefaultFlagValues
	on.Enabled = true
	// Newest first: set up, back to the defaults, on again; another flag set up.
	rows := historyRowsOf([]db.FlagHistoryEntry{
		entry("chatbot", db.DefaultFlagValues, on),
		entry("quiz", db.DefaultFlagValues, on),
		entry("quiz", on, db.DefaultFlagValues),
		entry("quiz", db.DefaultFlagValues, on),
	})
	if rows[0].First == "" || rows[3].First == "" {
		t.Errorf("first saves: %+v %+v", rows[0], rows[3])
	}
	if rows[1].First != "" || !slices.Equal(lines(rows[1]), []string{"Feature off → on"}) {
		t.Errorf("later save: %+v", rows[1])
	}
}

func TestHistory_NothingChangedAndUnreadableLines(t *testing.T) {
	rows := historyRowsOf([]db.FlagHistoryEntry{
		entry("quiz", live, live),
		{Key: "quiz", Action: db.FlagUpdated, Old: "enabled=1", New: live.String()},
		{Key: "quiz", Action: db.FlagUserAdded, UserEmail: "ash@example.com"},
		{Key: "quiz", Action: db.FlagUserRemoved},
	})
	if r := rows[0]; len(r.Changes) != 0 || r.First != "" || r.Raw != "" {
		t.Errorf("nothing changed: %+v", r)
	}
	if want := "enabled=1 → " + live.String(); rows[1].Raw != want || rows[1].All != nil {
		t.Errorf("unreadable: %+v", rows[1])
	}
	if rows[2].UserAction != "Added" || rows[2].User != "a***@example.com" || rows[3].UserAction != "Removed" || rows[3].User != "" {
		t.Errorf("users: %+v %+v", rows[2], rows[3])
	}
}
