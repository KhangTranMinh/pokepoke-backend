package home_test

import (
	"net/http"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestHome_LinksEveryAreaAndPage(t *testing.T) {
	e := server.NewEnv(t)
	body := e.Get(t, e.Login(t), menu.PathHome)
	for _, area := range menu.Areas() {
		server.MustContain(t, body, `<h2><a href="`+area.Path()+`">`+area.Title+`</a></h2>`, area.About)
		for _, item := range area.Items {
			server.MustContain(t, body, `<a href="`+item.Path+`">`+item.Label+`</a>`)
		}
	}
	if server.SideLink.MatchString(body) {
		t.Error("the list of the areas has no sidebar")
	}
}

func TestHome_AnAreaOpensItsFirstPage(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	for _, area := range menu.Areas() {
		rec := e.Do(http.MethodGet, area.Path(), nil, server.Cookie(c))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != area.Items[0].Path {
			t.Errorf("%s: %d to %q", area.Path(), rec.Code, rec.Header().Get("Location"))
		}
		if rec := e.Do(http.MethodGet, area.Path(), nil); rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("%s without login goes to %q", area.Path(), rec.Header().Get("Location"))
		}
	}
}
