package db

import "testing"

func TestAuthStore_UsersSessionsAndCascade(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.CreateUser(ctx, NewUser{ID: "u1", Email: "ash@example.com", EmailVerified: true, DisplayName: "Ash", CreatedAt: 10}); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateUser(ctx, NewUser{ID: "u2", Email: "ASH@example.com", DisplayName: "Dup", CreatedAt: 11}); err == nil {
		t.Fatal("email is unique, case-insensitively")
	}
	u, ok, err := d.GetUser(ctx, "u1")
	if err != nil || !ok || !u.EmailVerified || u.HasPassword || u.DisplayName != "Ash" || u.LinkedProviders == nil {
		t.Fatalf("%+v %v %v", u, ok, err)
	}
	if _, ok, _ := d.GetUser(ctx, "nope"); ok {
		t.Fatal("unknown user found")
	}
	if byMail, ok, err := d.GetUserByEmail(ctx, "Ash@Example.com"); err != nil || !ok || byMail.ID != "u1" {
		t.Fatalf("%+v %v %v", byMail, ok, err)
	}
	if _, ok, _ := d.GetUserByEmail(ctx, "x@y.z"); ok {
		t.Fatal("unknown email found")
	}
	if ok, err := d.UpdateDisplayName(ctx, "u1", "Red"); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, _ := d.UpdateDisplayName(ctx, "nope", "x"); ok {
		t.Fatal("update of unknown user reported success")
	}

	for i, h := range [][]byte{{1}, {2}} {
		if err := d.CreateSession(ctx, NewSession{ID: string(rune('a' + i)), UserID: "u1", TokenHash: h, DeviceName: "dev", Now: int64(100 + i), ExpiresAt: int64(200 + i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.CreateSession(ctx, NewSession{ID: "x", UserID: "ghost", TokenHash: []byte{9}, Now: 1, ExpiresAt: 2}); err == nil {
		t.Fatal("foreign key must reject an unknown user")
	}
	rec, ok, err := d.SessionByTokenHash(ctx, []byte{1})
	if err != nil || !ok || rec.UserID != "u1" || rec.DeviceName != "dev" {
		t.Fatalf("%+v %v %v", rec, ok, err)
	}
	if _, ok, _ := d.SessionByTokenHash(ctx, []byte{7}); ok {
		t.Fatal("unknown hash found")
	}
	if _, ok, _ := d.SessionByPrevTokenHash(ctx, []byte{1}); ok || rec.RotatedAt != 0 || string(rec.TokenHash) != "\x01" {
		t.Fatalf("a new session has no previous token: %+v", rec)
	}
	rot := Rotation{ID: "a", CurrentHash: []byte{1}, NewHash: []byte{5}, Now: 150, ExpiresAt: 999}
	if ok, err := d.RotateSession(ctx, rot); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := d.RotateSession(ctx, rot); err != nil || ok {
		t.Fatal("a stale current hash must not rotate", ok, err)
	}
	prev, ok, err := d.SessionByPrevTokenHash(ctx, []byte{1})
	if err != nil || !ok || prev.ID != "a" || prev.RotatedAt != 150 || prev.LastUsedAt != 150 || prev.ExpiresAt != 999 || string(prev.TokenHash) != "\x05" {
		t.Fatalf("%+v %v %v", prev, ok, err)
	}
	if _, ok, _ := d.SessionByTokenHash(ctx, []byte{1}); ok {
		t.Fatal("the old hash is still current")
	}
	list, err := d.ListSessions(ctx, "u1")
	if err != nil || len(list) != 2 || list[0].ID != "a" || list[0].ExpiresAt != 999 { // most recently used first
		t.Fatalf("%+v %v", list, err)
	}
	if n, err := d.DeleteExpiredSessions(ctx, 201); err != nil || n != 1 { // only "b" (expires 201)
		t.Fatalf("%d %v", n, err)
	}
	if ok, _ := d.DeleteUserSession(ctx, "other", "a"); ok {
		t.Fatal("deleted a session of another user")
	}
	if err := d.DeleteSessionByRefreshHash(ctx, []byte{1}); err != nil { // by the previous hash
		t.Fatal(err)
	}
	if _, ok, _ := d.SessionByTokenHash(ctx, []byte{5}); ok {
		t.Fatal("session survived delete by previous hash")
	}
	if err := d.DeleteSessionByRefreshHash(ctx, []byte{1}); err != nil { // unknown: no error
		t.Fatal(err)
	}

	// Deleting the user cascades to sessions and identities.
	if err := d.CreateSession(ctx, NewSession{ID: "c", UserID: "u1", TokenHash: []byte{3}, Now: 1, ExpiresAt: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO user_identities (provider, subject, user_id, email, created_at) VALUES ('google','s1','u1','ash@example.com',1)`); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := d.GetUser(ctx, "u1"); len(u.LinkedProviders) != 1 || u.LinkedProviders[0] != "google" {
		t.Fatalf("%+v", u)
	}
	if ok, err := d.DeleteUser(ctx, "u1"); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, _ := d.DeleteUser(ctx, "u1"); ok {
		t.Fatal("second delete reported success")
	}
	var n int
	for _, q := range []string{`SELECT COUNT(*) FROM sessions`, `SELECT COUNT(*) FROM user_identities`} {
		if err := d.Read.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %d %v", q, n, err)
		}
	}
}

func TestAuthStore_CreateUserWithIdentityIsAtomic(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	u := NewUser{ID: "u1", Email: "ash@example.com", EmailVerified: true, DisplayName: "Ash", CreatedAt: 5}
	id := Identity{Provider: "google", Subject: "sub-1", Email: "ash@example.com", CreatedAt: 5}
	if err := d.CreateUserWithIdentity(ctx, u, id); err != nil {
		t.Fatal(err)
	}
	got, ok, err := d.GetIdentity(ctx, "google", "sub-1")
	if err != nil || !ok || got.UserID != "u1" || got.Email != "ash@example.com" {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	if _, ok, _ := d.GetIdentity(ctx, "google", "nope"); ok {
		t.Fatal("unknown identity found")
	}
	// Same identity for another user: the whole transaction rolls back, no orphan user.
	if err := d.CreateUserWithIdentity(ctx, NewUser{ID: "u2", Email: "b@example.com", DisplayName: "B", CreatedAt: 6}, id); err == nil {
		t.Fatal("duplicate identity must fail")
	}
	if _, ok, _ := d.GetUser(ctx, "u2"); ok {
		t.Fatal("user u2 survived a failed identity insert")
	}
}
