package httpx_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

func chain(logger *slog.Logger, h http.HandlerFunc) http.Handler {
	return httpx.Chain(h, httpx.RequestID, httpx.Logging(logger), httpx.Recover(logger), httpx.BodyLimit(httpx.MaxBodyBytes))
}

func TestRecover_PanicReturns500WithoutDetails(t *testing.T) {
	var logs bytes.Buffer
	h := chain(slog.New(slog.NewJSONHandler(&logs, nil)), func(http.ResponseWriter, *http.Request) {
		panic("db password is hunter2")
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "goroutine") {
		t.Fatalf("response leaks details: %s", rec.Body)
	}
	var body httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "internal_error" || body.Error.RequestID == "" || body.Error.RequestID != rec.Header().Get("X-Request-Id") {
		t.Fatalf("body = %+v", body)
	}
	if !strings.Contains(logs.String(), "hunter2") || !strings.Contains(logs.String(), `"status":500`) {
		t.Fatalf("panic and 500 status should be logged server side: %s", logs.String())
	}
}

func TestRecover_AbortHandlerIsRepanicked(t *testing.T) {
	h := chain(slog.New(slog.NewJSONHandler(io.Discard, nil)), func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	defer func() {
		if r := recover(); r != any(http.ErrAbortHandler) {
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	t.Fatal("expected panic")
}

func TestBodyLimit_OversizedBodyReturns413(t *testing.T) {
	decode := func(w http.ResponseWriter, r *http.Request) {
		var v map[string]string
		if httpx.DecodeJSON(w, r, &v) {
			httpx.WriteJSON(w, http.StatusOK, v)
		}
	}
	big := `{"a":"` + strings.Repeat("x", httpx.MaxBodyBytes) + `"}`

	tests := []struct {
		name          string
		body          io.Reader
		contentLength int64 // -1 = unknown (chunked)
		wantStatus    int
		wantCode      string
	}{
		{"declared length over limit", strings.NewReader(big), int64(len(big)), 413, "payload_too_large"},
		{"unknown length over limit", strings.NewReader(big), -1, 413, "payload_too_large"},
		{"within limit", strings.NewReader(`{"a":"b"}`), 9, 200, ""},
		{"invalid JSON", strings.NewReader(`{`), 1, 400, "invalid_body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := chain(slog.New(slog.NewJSONHandler(io.Discard, nil)), decode)
			req := httptest.NewRequest(http.MethodPost, "/x", tt.body)
			req.ContentLength = tt.contentLength
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tt.wantStatus, rec.Body)
			}
			if rec.Header().Get("X-Request-Id") == "" {
				t.Fatal("missing X-Request-Id")
			}
			if tt.wantCode != "" {
				var body httpx.ErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != tt.wantCode {
					t.Fatalf("body = %s (%v), want code %s", rec.Body, err, tt.wantCode)
				}
			}
		})
	}
}

func TestWriteErrorDetail_ExtraFields(t *testing.T) {
	left := 3
	rec := httptest.NewRecorder()
	httpx.WriteErrorDetail(rec, httptest.NewRequest(http.MethodGet, "/", nil), 400,
		httpx.ErrorDetail{Code: "invalid_otp", Message: "OTP is incorrect", AttemptsLeft: &left, Fields: []string{"otp"}})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"attemptsLeft":3`) || !strings.Contains(rec.Body.String(), `"fields":["otp"]`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
}

func TestLogging_RecordsImplicitAndExplicitStatus(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := chain(logger, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		w.WriteHeader(http.StatusOK) // second call must not change the logged status
	})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/t", nil))
	if !strings.Contains(logs.String(), `"status":418`) {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestLogging_QuietsSuccessfulAdminRequestsOnly(t *testing.T) {
	tests := []struct {
		name, path string
		status     int
		logged     bool
	}{
		{"admin root 200 is skipped", "/admin", 200, false},
		{"admin page 200 is skipped", "/admin/operations/devices", 200, false},
		{"admin static 200 is skipped", "/admin/static/style.css", 200, false},
		{"admin redirect is skipped", "/admin", 303, false},
		{"admin 400 is logged", "/admin/login", 400, true},
		{"admin 401 is logged", "/admin/login", 401, true},
		{"admin 404 is logged", "/admin/nope", 404, true},
		{"admin 500 is logged", "/admin", 500, true},
		{"adminx is logged", "/adminx", 200, true},
		{"administrator is logged", "/administrator", 200, true},
		{"api is logged", "/v1/pokemon", 200, true},
		{"nested admin is logged", "/v1/admin", 200, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := chain(slog.New(slog.NewJSONHandler(&logs, nil)), func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			})
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.path, nil))
			if got := strings.Contains(logs.String(), `"msg":"request"`); got != tt.logged {
				t.Fatalf("logged = %v, want %v: %s", got, tt.logged, logs.String())
			}
		})
	}
}

func TestLogPath_MasksTheCodeOfPaymentLinks(t *testing.T) {
	for in, want := range map[string]string{
		"/pay/Secret":        "/pay/***",
		"//pay/Secret":       "//pay/***",
		"/a/../PAY/Secret/x": "/a/../pay/***",
		"/pay/":              "/pay/***",
		"/pay":               "/pay",
		"/v1/payments/abc":   "/v1/payments/abc",
	} {
		if got := httpx.LogPath(in); got != want {
			t.Errorf("LogPath(%q) = %q, want %q", in, got, want)
		}
	}
}
