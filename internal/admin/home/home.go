// Package home is the first page after the sign-in: the areas of /admin and
// their pages. It reads no data.
package home

import (
	"embed"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
)

//go:embed home.html
var files embed.FS

// Page is the list of the areas.
type Page struct{ screen *sharedui.Screen }

// NewPage parses the page.
func NewPage(site *sharedui.Site) (*Page, error) {
	screen, err := site.Screen("home", files, sharedui.Options{})
	if err != nil {
		return nil, err
	}
	return &Page{screen: screen}, nil
}

// Routes adds the list, and for each area a route to its first page.
func (p *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathHome, p.getPage)
	handle("GET "+menu.PathHome+"/{$}", p.getPage)
	for _, area := range menu.Areas() {
		handle("GET "+area.Path(), redirectTo(area.Items[0].Path))
	}
}

func (p *Page) getPage(w http.ResponseWriter, r *http.Request) {
	// An account of one area has nothing to choose.
	if me := sharedui.IdentityFrom(r.Context()); !me.Full && len(me.Areas()) > 0 {
		http.Redirect(w, r, me.Areas()[0].Path(), http.StatusSeeOther)
		return
	}
	p.screen.Render(w, r, http.StatusOK, p.screen.View(r, "", nil))
}

func redirectTo(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, path, http.StatusSeeOther) }
}
