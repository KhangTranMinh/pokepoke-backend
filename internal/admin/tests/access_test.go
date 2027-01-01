package tests_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestAccess_AStaffAccountOpensItsAreaAndNoOther(t *testing.T) {
	e := server.NewEnv(t)
	for _, own := range menu.Areas() {
		t.Run(own.Dir(), func(t *testing.T) {
			c := e.LoginAs(t, "staff-"+own.Dir(), own.Dir())
			if rec := e.Do(http.MethodGet, menu.PathHome, nil, server.Cookie(c)); rec.Header().Get("Location") != own.Path() {
				t.Errorf("the home page leads to %q", rec.Header().Get("Location"))
			}
			for _, area := range menu.Areas() {
				paths := []string{area.Path()}
				for _, item := range area.Items {
					paths = append(paths, item.Path)
				}
				for _, path := range paths {
					got := e.Do(http.MethodGet, path, nil, server.Cookie(c))
					if refused := got.Code == http.StatusForbidden; refused != (area.Title != own.Title) {
						t.Errorf("GET %s = %d", path, got.Code)
					}
				}
			}
			header, _, _ := strings.Cut(e.Get(t, c, own.Items[0].Path), "</header>")
			if all, _ := links(areaLink, header); len(all) != 1 || all[0] != own.Title {
				t.Errorf("areas in the header = %v", all)
			}
			if strings.Contains(header, menu.PathStaff) || !strings.Contains(header, "staff-"+own.Dir()) {
				t.Error("the header links the staff page or hides who is signed in")
			}
		})
	}
}

func TestAccess_PostsAndTheStaffPageAreRefusedToo(t *testing.T) {
	e := server.NewEnv(t)
	c := e.LoginAs(t, "ann", "crm")
	for _, path := range []string{"/admin/money/credit/apply", "/admin/release/flags/apply", "/admin/operations/rewards/stock/apply", menu.PathStaff, menu.PathStaff + "/password", menu.PathStaff + "/delete"} {
		if code, _, _ := e.Post(c, path, url.Values{"username": {"ann"}, "password": {"new password"}}); code != http.StatusForbidden {
			t.Errorf("POST %s = %d, want 403", path, code)
		}
	}
	for _, path := range []string{menu.PathStaff, menu.PathStaff + "/edit?user=ann"} {
		if rec := e.Do(http.MethodGet, path, nil, server.Cookie(c)); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s = %d, want 403", path, rec.Code)
		}
	}
}

func TestAccess_AChangeCarriesTheNameOfWhoMadeIt(t *testing.T) {
	e := server.NewEnv(t)
	c := e.LoginAs(t, "ann", "release")
	rec := e.Do(http.MethodPost, menu.PathApp+"/apply", server.AppValues(e.CSRF(t, c), "ios", "2.0.0", "", ""), server.Cookie(c))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body)
	}
	hist, err := e.DB.AppConfigHistory(t.Context(), 1)
	if err != nil || len(hist) != 1 || hist[0].ChangedBy != "ann" {
		t.Errorf("history = %+v, %v", hist, err)
	}
}

func TestIdentity_WhatBelongsToNoAreaIsClosed(t *testing.T) {
	admin, ann, nobody, gone := sharedui.Identity{Full: true}, sharedui.Identity{Area: "crm"}, sharedui.Identity{}, sharedui.Identity{Area: "old"}
	for path, want := range map[string][4]bool{
		"/admin":                       {true, true, true, true},
		"/admin/{$}":                   {true, true, true, true},
		"/admin/crm":                   {true, true, false, false},
		"/admin/crm/segments/apply":    {true, true, false, false},
		"/admin/crmx":                  {true, false, false, false},
		"/admin/money/credit":          {true, false, false, false},
		"/admin/staff":                 {true, false, false, false},
		"/admin/something/added/later": {true, false, false, false},
	} {
		if got := [4]bool{admin.MayOpen(path), ann.MayOpen(path), nobody.MayOpen(path), gone.MayOpen(path)}; got != want {
			t.Errorf("%s: admin, crm, nobody, removed area = %v, want %v", path, got, want)
		}
	}
}
