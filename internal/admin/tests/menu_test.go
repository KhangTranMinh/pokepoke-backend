package tests_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestMenu_GroupsAndTheActivePageOnEveryPage(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	groups := map[string][]string{
		"Monitor":    {"Overview", "Traffic", "Log", "Push"},
		"Operations": {"Users", "Devices", "Quizzes", "Chatbot", "Rewards"},
		"CRM":        {"Events", "Journeys", "Segments", "Campaigns"},
		"Release":    {"Feature flags", "App versions"},
		"Money":      {"Credit", "Transactions", "Subscriptions", "Test cards"},
	}
	order := []string{"Monitor", "Operations", "CRM", "Release", "Money"}
	navigation := menu.Navigation()
	if len(navigation) != len(order) {
		t.Fatalf("%d groups", len(navigation))
	}
	for i, g := range navigation {
		var labels []string
		for _, item := range g.Items {
			labels = append(labels, item.Label)
		}
		if g.Title != order[i] || !slices.Equal(labels, groups[g.Title]) {
			t.Errorf("group %d = %q %v", i, g.Title, labels)
		}
	}
	for _, g := range navigation {
		for _, item := range g.Items {
			body := e.Get(t, c, item.Path)
			var active, all []string
			for _, m := range server.SideLink.FindAllStringSubmatch(body, -1) {
				all = append(all, m[3])
				if m[2] != "" {
					active = append(active, m[3])
				}
			}
			if len(all) != 19 || !slices.Equal(active, []string{item.Label}) {
				t.Errorf("%s: %d menu entries, active %v", item.Path, len(all), active)
			}
			for _, title := range order {
				server.MustContain(t, body, `<p class="side-title">`+title+`</p>`)
			}
			server.MustContain(t, body, "<title>"+item.Label+" · ", `action="/admin/logout"`)
			if server.ForeignScript(body) || len(server.OwnScript.FindAllString(body, -1)) != 1 {
				t.Errorf("%s: want exactly the dashboard's own script", item.Path)
			}
		}
	}
	if body := e.Do(http.MethodGet, "/admin/login", nil).Body.String(); strings.Contains(body, "<script") || strings.Contains(body, `class="side"`) {
		t.Error("the login page needs no script and has no menu")
	}
}
