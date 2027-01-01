package tests_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

// areaLink finds the links between the areas in the header.
var areaLink = regexp.MustCompile(`<a href="(/admin/[a-z]+)"( class="active" aria-current="true")?>([^<]+)</a>`)

func TestMenu_EveryPageShowsItsAreaAndTheWayToTheOthers(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	want := []struct {
		title  string
		labels []string
	}{
		{"Monitor", []string{"Overview", "Traffic", "Log", "Push"}},
		{"Operations", []string{"Users", "Devices", "Quizzes", "Chatbot", "Rewards"}},
		{"CRM", []string{"Events", "Journeys", "Segments", "Campaigns"}},
		{"Release", []string{"Feature flags", "App versions"}},
		{"Money", []string{"Credit", "Transactions", "Subscriptions", "Test cards"}},
	}
	areas := menu.Areas()
	if len(areas) != len(want) {
		t.Fatalf("%d areas", len(areas))
	}
	titles := make([]string, 0, len(want))
	for _, w := range want {
		titles = append(titles, w.title)
	}
	for i, area := range areas {
		if area.Title != want[i].title {
			t.Errorf("area %d = %q", i, area.Title)
		}
		for _, item := range area.Items {
			if !strings.HasPrefix(item.Path, area.Path()+"/") {
				t.Errorf("%s is not under %s", item.Path, area.Path())
			}
			body := e.Get(t, c, item.Path)
			all, active := links(server.SideLink, body)
			if !slices.Equal(all, want[i].labels) || !slices.Equal(active, []string{item.Label}) {
				t.Errorf("%s: menu %v, active %v", item.Path, all, active)
			}
			header, _, _ := strings.Cut(body, "</header>")
			all, active = links(areaLink, header)
			if !slices.Equal(all, titles) || !slices.Equal(active, []string{area.Title}) {
				t.Errorf("%s: areas %v, active %v", item.Path, all, active)
			}
			server.MustContain(t, body, "<title>"+item.Label+" · ", `action="/admin/logout"`)
			if server.ForeignScript(body) || len(server.OwnScript.FindAllString(body, -1)) != 1 {
				t.Errorf("%s: want exactly the dashboard's own script", item.Path)
			}
		}
	}
	if body := e.Do(http.MethodGet, "/admin/login", nil).Body.String(); strings.Contains(body, "<script") || strings.Contains(body, `class="side"`) || strings.Contains(body, `class="areas"`) {
		t.Error("the login page needs no script and has no menu")
	}
}

// links are the labels link finds in body, and those marked as active.
func links(link *regexp.Regexp, body string) (all, active []string) {
	for _, m := range link.FindAllStringSubmatch(body, -1) {
		all = append(all, m[3])
		if m[2] != "" {
			active = append(active, m[3])
		}
	}
	return all, active
}
