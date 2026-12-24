package push

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/option"
)

func newTestSender(t *testing.T, h http.HandlerFunc) *FCMSender {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s, err := NewFCMSender(t.Context(), "pokepoke2026", option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testMessage() Message {
	return Message{
		Topic: "random-pokemon-prod",
		Data: map[string]string{
			"type": "random_pokemon", "pokemonId": "25", "pokemonName": "pikachu",
			"imageUrl": "https://pokepoke-prod.duckdns.org/images/thumb/25.png", "slotAt": "2026-12-10T06:00:00Z",
		},
		TTL:         6 * time.Hour,
		CollapseKey: "random_pokemon",
	}
}

func TestFCMSender_PostsContractPayload(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody map[string]any
	s := newTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"projects/pokepoke2026/messages/0:123"}`))
	})
	id, err := s.Send(t.Context(), testMessage())
	if err != nil {
		t.Fatal(err)
	}
	if id != "projects/pokepoke2026/messages/0:123" {
		t.Errorf("message id = %q", id)
	}
	if gotMethod != http.MethodPost || !strings.HasSuffix(gotPath, "/projects/pokepoke2026/messages:send") {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	// The library writes collapseKey (camelCase); FCM accepts it as collapse_key (proto JSON).
	wantJSON := `{"message":{"topic":"random-pokemon-prod","data":{"type":"random_pokemon","pokemonId":"25","pokemonName":"pikachu","imageUrl":"https://pokepoke-prod.duckdns.org/images/thumb/25.png","slotAt":"2026-12-10T06:00:00Z"},"android":{"priority":"HIGH","ttl":"21600s","collapseKey":"random_pokemon"}}}`
	var want map[string]any
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	gotJSON, _ := json.Marshal(gotBody)
	wantNorm, _ := json.Marshal(want)
	if string(gotJSON) != string(wantNorm) {
		t.Errorf("body =\n%s\nwant\n%s", gotJSON, wantNorm)
	}
	if _, ok := gotBody["message"].(map[string]any)["notification"]; ok {
		t.Error("the message must be data-only (no notification block)")
	}
}

func TestFCMSender_StatusMapping(t *testing.T) {
	tests := []struct {
		status    int
		permanent bool
	}{
		{http.StatusBadRequest, true},
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusNotFound, true},
		{http.StatusTooManyRequests, false},
		{http.StatusInternalServerError, false},
		{http.StatusServiceUnavailable, false},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			s := newTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":{"message":"nope","status":"X"}}`))
			})
			_, err := s.Send(t.Context(), testMessage())
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := errors.Is(err, ErrPermanent); got != tt.permanent {
				t.Errorf("status %d: permanent = %v, want %v (%v)", tt.status, got, tt.permanent, err)
			}
		})
	}
}

func TestFCMSender_NetworkErrorIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more
	s, err := NewFCMSender(t.Context(), "p", option.WithEndpoint(url), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(t.Context(), testMessage()); err == nil || errors.Is(err, ErrPermanent) {
		t.Errorf("err = %v, want a transient error", err)
	}
}

func TestCredentialOptions(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "fcm.json")
	if err := os.WriteFile(key, []byte(`{"type":"service_account"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		file, dir string
		wantErr   string
	}{
		"explicit file":                  {file: key},
		"credentials directory fallback": {dir: dir},
		"nothing configured":             {wantErr: "no FCM credentials"},
		"missing file":                   {file: filepath.Join(dir, "none.json"), wantErr: "open FCM credentials file"},
		"missing file in directory":      {dir: t.TempDir(), wantErr: "open FCM credentials file"},
	} {
		t.Run(name, func(t *testing.T) {
			opts, err := CredentialOptions(tt.file, tt.dir)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || len(opts) == 0 {
				t.Fatalf("opts=%v err=%v", opts, err)
			}
		})
	}
}
