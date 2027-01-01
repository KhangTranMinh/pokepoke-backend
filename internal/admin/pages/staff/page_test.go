package staff_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

const password = "pikachu-2027"

func TestStaffPage_AddedAccountSignsInUntilItsPasswordChanges(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	form := url.Values{"csrf": {e.CSRF(t, c)}, "username": {" Ann "}, "area": {"money"}, "password": {password}}
	code, _, location := e.Post(c, "/admin/staff", form)
	if code != http.StatusSeeOther || location != "/admin/staff?done=added" {
		t.Fatalf("add = %d %q", code, location)
	}
	body := e.Get(t, c, location)
	server.MustContain(t, body, "Account created", `href="/admin/staff/edit?user=ann"`, "<td>Money</td>")
	if strings.Contains(body, "$2a$") || strings.Contains(e.Stdout.String(), password) {
		t.Error("a password or its hash is shown or logged")
	}

	signIn := func(pass, ip string) *http.Cookie {
		rec := e.Do(http.MethodPost, "/admin/login", server.Creds("ANN", pass), server.IP(ip))
		if rec.Code != http.StatusSeeOther {
			return nil
		}
		return server.SessionCookie(t, rec)
	}
	ann := signIn(password, "203.0.113.1")
	if ann == nil {
		t.Fatal("the new account can not sign in")
	}
	e.Get(t, ann, "/admin/money/credit")

	server.MustContain(t, e.Get(t, c, "/admin/staff/edit?user=ann"), "New password", "Delete ann")
	form = url.Values{"csrf": {e.CSRF(t, c)}, "username": {"ann"}, "password": {"another-one"}}
	if code, _, location = e.Post(c, "/admin/staff/password", form); code != http.StatusSeeOther || location != "/admin/staff?done=password" {
		t.Fatalf("password = %d %q", code, location)
	}
	if rec := e.Do(http.MethodGet, "/admin/money/credit", nil, server.Cookie(ann)); rec.Code != http.StatusSeeOther {
		t.Errorf("the old session still works: %d", rec.Code)
	}
	if signIn(password, "203.0.113.2") != nil {
		t.Error("the old password still works")
	}
	if ann = signIn("another-one", "203.0.113.3"); ann == nil {
		t.Fatal("the new password does not work")
	}

	if code, _, location = e.Post(c, "/admin/staff/delete", form); code != http.StatusSeeOther || location != "/admin/staff?done=deleted" {
		t.Fatalf("delete = %d %q", code, location)
	}
	if rec := e.Do(http.MethodGet, "/admin/money/credit", nil, server.Cookie(ann)); rec.Code != http.StatusSeeOther {
		t.Errorf("a deleted account is still signed in: %d", rec.Code)
	}
	server.MustContain(t, e.Get(t, c, location), "No accounts yet")
	e.Get(t, c, "/admin/money/credit") // the admin's own session is untouched
}

func TestStaffPage_ARefusedFormSaysWhyAndStoresNothing(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	e.LoginAs(t, "taken", "crm")
	for name, tt := range map[string]struct{ username, area, password, want string }{
		"bad username":   {"a b", "crm", password, "3 to 32 characters"},
		"the admin":      {"Admin", "crm", password, "is taken"},
		"taken":          {"taken", "money", password, "is taken"},
		"no area":        {"bob", "", password, "choose an area"},
		"unknown area":   {"bob", "staff", password, "choose an area"},
		"short password": {"bob", "crm", "1234567", "8 to 72 characters"},
		"long password":  {"bob", "crm", strings.Repeat("a", 73), "8 to 72 characters"},
	} {
		code, body, _ := e.Post(c, "/admin/staff", url.Values{"csrf": {e.CSRF(t, c)}, "username": {tt.username}, "area": {tt.area}, "password": {tt.password}})
		if code != http.StatusBadRequest || !strings.Contains(body, tt.want) || strings.Contains(body, tt.password) {
			t.Errorf("%s: %d, said why = %v", name, code, strings.Contains(body, tt.want))
		}
	}
	if list, err := e.DB.ListStaff(t.Context()); err != nil || len(list) != 1 {
		t.Errorf("accounts = %v, %v", list, err)
	}
	form := url.Values{"csrf": {e.CSRF(t, c)}, "username": {"taken"}, "password": {"short"}}
	if code, body, _ := e.Post(c, "/admin/staff/password", form); code != http.StatusBadRequest || !strings.Contains(body, "Delete taken") {
		t.Errorf("short new password = %d", code)
	}
	form.Set("username", "nobody")
	if code, _, _ := e.Post(c, "/admin/staff/delete", form); code != http.StatusNotFound {
		t.Errorf("deleting nobody = %d", code)
	}
	form.Del("csrf")
	if code, _, _ := e.Post(c, "/admin/staff/delete", form); code != http.StatusForbidden {
		t.Errorf("without the token = %d", code)
	}
}

func TestStaffPage_ADatabaseFailureIsNotAnEmptyList(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	_ = e.DB.Close()
	if rec := e.Do(http.MethodGet, "/admin/staff", nil, server.Cookie(c)); rec.Code != http.StatusInternalServerError {
		t.Errorf("list = %d", rec.Code)
	}
	for _, path := range []string{"/admin/staff", "/admin/staff/password", "/admin/staff/delete"} {
		form := url.Values{"csrf": {token}, "username": {"ann"}, "area": {"crm"}, "password": {password}}
		if code, _, _ := e.Post(c, path, form); code != http.StatusInternalServerError {
			t.Errorf("POST %s = %d", path, code)
		}
	}
	// A staff sign-in needs the database, the admin's does not.
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("ann", password), server.IP("203.0.113.7")); rec.Code != http.StatusInternalServerError {
		t.Errorf("staff sign-in = %d", rec.Code)
	}
	e.Login2(t)
}
