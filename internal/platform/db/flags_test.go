package db

import (
	"path/filepath"
	"testing"
)

func TestFeatureFlags_SaveListAndUsers(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateUser(t.Context(), NewUser{ID: "u1", Email: "a@x.io", DisplayName: "A", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	c := FlagChange{Key: "quiz", ChangedAt: 5, ChangedBy: "admin", RequestID: "r"}
	v := FlagValues{Enabled: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "1.2.0", Percent: 30}
	old, changed, err := d.SaveFeatureFlag(t.Context(), c, v)
	if err != nil || !changed || old != DefaultFlagValues {
		t.Fatalf("first save: %+v %v %v", old, changed, err)
	}
	if old, changed, err = d.SaveFeatureFlag(t.Context(), c, v); err != nil || changed || old != v {
		t.Fatalf("same values: %+v %v %v", old, changed, err)
	}
	stored, err := d.FeatureFlags(t.Context())
	if err != nil || len(stored) != 1 || stored["quiz"] != v {
		t.Fatalf("stored: %+v %v", stored, err)
	}

	if _, err := d.SetFeatureFlagUser(t.Context(), c, "nobody", true); err == nil {
		t.Error("listed a user that does not exist")
	}
	for i, want := range []bool{true, false} {
		if got, err := d.SetFeatureFlagUser(t.Context(), c, "u1", true); err != nil || got != want {
			t.Fatalf("add %d: %v %v", i, got, err)
		}
	}
	ids, err := d.FeatureFlagUserIDs(t.Context())
	if err != nil || len(ids["quiz"]) != 1 {
		t.Fatalf("ids: %v %v", ids, err)
	}
	users, err := d.FeatureFlagUsers(t.Context(), "quiz")
	if err != nil || len(users) != 1 || users[0] != (FlagUser{ID: "u1", Email: "a@x.io", DisplayName: "A", AddedAt: 5, AddedBy: "admin"}) {
		t.Fatalf("users: %+v %v", users, err)
	}
	if got, err := d.SetFeatureFlagUser(t.Context(), c, "u1", false); err != nil || !got {
		t.Fatalf("remove: %v %v", got, err)
	}
	h, err := d.FeatureFlagHistory(t.Context(), "quiz", 10)
	if err != nil || len(h) != 3 || h[0].Action != FlagUserRemoved || h[0].UserEmail != "a@x.io" || h[2].Action != FlagUpdated {
		t.Fatalf("history: %+v %v", h, err)
	}
	if other, err := d.FeatureFlagHistory(t.Context(), "chatbot", 10); err != nil || len(other) != 0 {
		t.Fatalf("history of another key: %+v %v", other, err)
	}
}
