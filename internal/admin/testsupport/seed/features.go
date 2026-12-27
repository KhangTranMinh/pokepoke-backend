package seed

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// QuizPokemon are the names Catalog adds.
var QuizPokemon = []string{
	"bulbasaur", "ivysaur", "venusaur", "charmander", "charmeleon", "charizard",
	"squirtle", "wartortle", "blastoise", "caterpie", "metapod", "butterfree",
}

// Catalog fills the catalog with QuizPokemon (id = index + 1), artwork cached.
func Catalog(t *testing.T, e *server.Env) {
	t.Helper()
	items := make([]db.CatalogItem, len(QuizPokemon))
	for i, n := range QuizPokemon {
		items[i] = db.CatalogItem{ID: int64(i + 1), Name: n}
	}
	if err := e.DB.ApplyCatalog(t.Context(), items, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	art := fakes.Artwork(t, true)
	for i := range QuizPokemon {
		id := int64(i + 1)
		if err := e.Images.Save(id, art, art); err != nil {
			t.Fatal(err)
		}
		if err := e.DB.SetImageStatus(t.Context(), id, images.StatusCached); err != nil {
			t.Fatal(err)
		}
	}
}

// App saves the version gate of a platform.
func App(t *testing.T, e *server.Env, platform string, s appconfig.Settings) {
	t.Helper()
	if _, err := e.Cfg.Apps.Save(t.Context(), platform, s, "admin", "test"); err != nil {
		t.Fatal(err)
	}
}
