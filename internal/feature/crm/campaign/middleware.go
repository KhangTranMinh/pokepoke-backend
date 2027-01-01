package campaign

// Header X-InApp-Pending trên response của mọi API đã đăng nhập. User lấy từ auth.Require (auth.RequestUser, mỗi request
// một biến riêng nên không lẫn giữa các user). Request không có Authorization thì không làm gì.

import (
	"context"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// HeaderPending tells the app to fetch its in-app messages (api.md §21).
const HeaderPending = "X-InApp-Pending"

// instantTimeout bounds what a request waits for a message without a wait.
const instantTimeout = 2 * time.Second

// instantEvents are the instant triggers a request recorded, by user.
type instantEvents map[string]map[string]bool

type instantEventsKey struct{}

// OnEvent is the listener of server and app events (events.Service.Listen). It is
// called inside a transaction, so it only takes a note.
func (s *Service) OnEvent(ctx context.Context, userID, name string) {
	n, ok := ctx.Value(instantEventsKey{}).(instantEvents)
	if !ok || userID == "" || !s.isInstant(name) {
		return
	}
	if n[userID] == nil {
		n[userID] = map[string]bool{}
	}
	n[userID][name] = true
}

// Middleware adds HeaderPending to authenticated responses.
func (s *Service) Middleware(f flags.Checker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.BearerToken(r) == "" {
				next.ServeHTTP(w, r)
				return
			}
			ctx, user := auth.WithRequestUser(r.Context())
			n := instantEvents{}
			r = r.WithContext(context.WithValue(ctx, instantEventsKey{}, n))
			next.ServeHTTP(&headerWriter{ResponseWriter: w, before: func() {
				s.announce(r, f, user.UserID, n, w.Header())
			}}, r)
		})
	}
}

// announce runs just before the response of an authenticated request is written.
func (s *Service) announce(r *http.Request, f flags.Checker, userID string, n instantEvents, h http.Header) {
	if userID == "" {
		return
	}
	if names := n[userID]; len(names) > 0 {
		// The handler's transaction is committed; a client that left does not stop it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), instantTimeout)
		defer cancel()
		if err := s.RunInstant(ctx, userID, names); err != nil {
			s.log.ErrorContext(ctx, "campaigns: instant message failed", "requestId", httpx.RequestIDFrom(ctx), "error", err)
		}
	}
	// The list answers the header: announcing on it would make the app ask again.
	if r.Method == http.MethodGet && r.URL.Path == messagesPath {
		return
	}
	if !s.Pending(userID) || !f.Enabled(r.Context(), flags.InAppMessage, flags.Subject{
		UserID: userID, InstallationID: httpx.InstallationID(r),
		Platform: r.Header.Get(appconfig.HeaderPlatform), Version: r.Header.Get(appconfig.HeaderVersion),
	}) {
		return
	}
	h.Set(HeaderPending, "1")
}

// headerWriter runs before once, ahead of the status line.
type headerWriter struct {
	http.ResponseWriter
	before func()
	done   bool
}

func (w *headerWriter) flushHeader() {
	if !w.done {
		w.done = true
		w.before()
	}
}

// WriteHeader implements http.ResponseWriter.
func (w *headerWriter) WriteHeader(code int) {
	w.flushHeader()
	w.ResponseWriter.WriteHeader(code)
}

// Write implements http.ResponseWriter.
func (w *headerWriter) Write(p []byte) (int, error) {
	w.flushHeader()
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *headerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
