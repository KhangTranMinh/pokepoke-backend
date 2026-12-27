package credit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
)

// tokenIsUser treats the bearer token as the user id.
type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

func (e *testEnv) get(path, user string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	NewHandler(e.svc, tokenIsUser{}, slog.New(slog.DiscardHandler)).Register(mux)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func assertJSON(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, cache %q: %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// The field names are the contract of api.md §14.
func TestHandler_BalanceAndEntriesJSON(t *testing.T) {
	e := newEnv(t, 20, "u1", "u2")
	assertJSON(t, e.get("/v1/me/credit", "u1"), `{"balance":20,"updatedAt":"2026-12-28T08:00:00Z"}`)
	if _, err := e.svc.Adjust(t.Context(), "u1", 50, "a secret note", "n1", "admin", "r"); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, e.get("/v1/me/credit/entries", "u1"),
		`{"items":[{"id":2,"amount":50,"balanceAfter":70,"reason":"admin_adjust","createdAt":"2026-12-28T08:00:00Z"},`+
			`{"id":1,"amount":20,"balanceAfter":20,"reason":"welcome","createdAt":"2026-12-28T08:00:00Z"}],"nextCursor":null}`)

	var page struct {
		Items      []struct{ ID int64 }
		NextCursor string
	}
	rec := e.get("/v1/me/credit/entries?limit=1", "u1")
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.NextCursor == "" || len(page.Items) != 1 {
		t.Fatal(rec.Body, err)
	}
	assertJSON(t, e.get("/v1/me/credit/entries?limit=1&cursor="+page.NextCursor, "u1"),
		`{"items":[{"id":1,"amount":20,"balanceAfter":20,"reason":"welcome","createdAt":"2026-12-28T08:00:00Z"}],"nextCursor":null}`)

	// Another user sees only their own entries, even with u1's cursor.
	assertJSON(t, e.get("/v1/me/credit/entries?cursor="+page.NextCursor, "u2"), `{"items":[],"nextCursor":null}`)
	rec = e.get("/v1/me/credit/entries", "u2")
	if strings.Contains(rec.Body.String(), `"amount":50`) {
		t.Fatal("sees another user's entries: ", rec.Body)
	}
}

func TestHandler_FirstEntriesCallGivesTheGift(t *testing.T) {
	e := newEnv(t, 20, "u1")
	rec := e.get("/v1/me/credit/entries", "u1")
	if !strings.Contains(rec.Body.String(), `"reason":"welcome"`) {
		t.Fatal(rec.Body)
	}
}

func TestHandler_Errors(t *testing.T) {
	e := newEnv(t, 20, "u1")
	for _, path := range []string{"/v1/me/credit", "/v1/me/credit/entries"} {
		if rec := e.get(path, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: %d", path, rec.Code)
		}
		// The token of a deleted account.
		if rec := e.get(path, "gone"); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s deleted user: %d", path, rec.Code)
		}
	}
	for _, q := range []string{"limit=0", "limit=51", "limit=x", "cursor=!!", "cursor=eA", "cursor=MA"} {
		rec := e.get("/v1/me/credit/entries?"+q, "u1")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_parameter"`) {
			t.Errorf("%s: %d %s", q, rec.Code, rec.Body)
		}
	}
	for _, q := range []string{"limit=50", "limit=&cursor="} {
		if rec := e.get("/v1/me/credit/entries?"+q, "u1"); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
	_ = e.db.Close()
	if rec := e.get("/v1/me/credit", "u1"); rec.Code != http.StatusInternalServerError {
		t.Errorf("closed database: %d", rec.Code)
	}
}
