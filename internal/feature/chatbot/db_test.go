package chatbot

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// The engine over the real store: what is synced and cached is what it knows.
func TestEngine_ReadsTheDatabase(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "chatbot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := database.ApplyCatalog(ctx, []db.CatalogItem{{ID: 25, Name: "pikachu"}}, 1); err != nil {
		t.Fatal(err)
	}
	payload := `{"id":25,"name":"pikachu","types":["electric"],"stats":[{"name":"speed","baseValue":90}],
		"evolutionChain":{"pokemon":{"id":25,"name":"pikachu"},"condition":null,"evolvesTo":[]}}`
	if err := database.SaveDetail(ctx, 25, payload, 2, `["electric"]`); err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(database, clock.RealClock{}, "https://img.test/images", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.Answer(ctx, Query{Text: "tốc độ của Pikachu"})
	if err != nil || r.Intent != intentStat || !r.Chargeable {
		t.Fatalf("%v %+v", err, r)
	}
}
