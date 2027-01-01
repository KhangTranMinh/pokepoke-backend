package accounts_test

import (
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestUsers_ShowsCountsChartsAndTopFavourites(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/operations/users"), "No favourites yet.", "New users per day", "0 in total")

	seed.Activity(t, e)
	now := e.Clk.Now().UnixMilli()
	for _, q := range []string{
		"INSERT INTO users (id, email, display_name, created_at) VALUES ('u1', 'u1@example.com', 'n', ?1)",
		"INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES ('u1', 25, ?1)",
		"INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES ('u1', 1, ?1)",
		"INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s', 'u1', x'01', ?1, ?1, ?1 + 1000)",
	} {
		if _, err := e.DB.Write.ExecContext(t.Context(), q, now); err != nil {
			t.Fatal(err)
		}
	}
	body := e.Get(t, c, "/admin/operations/users")
	server.MustContain(t, body, "pikachu", "bulbasaur", `<dd class="value">2.0</dd>`, "Tue Dec 15: 1 new users", "Tue Dec 15: 2 new installations", "Sat Dec 5: 1 new installations")
	if strings.Contains(body, "u1@example.com") {
		t.Error("the page shows an email")
	}
}
