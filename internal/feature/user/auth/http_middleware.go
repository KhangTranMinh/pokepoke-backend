package auth

// Kiểm đăng nhập cho mọi route cần token; các tính năng khác bọc route của mình bằng Require / Optional.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Kiểu riêng làm khóa để không đụng khóa của package khác trong cùng context.
type ctxKey struct{}

// PrincipalFrom returns the authenticated caller set by Require.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Authenticator is what the middleware needs (implemented by *Service).
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Principal, error)
}

// BearerToken extracts the token of an "Authorization: Bearer <token>" header.
func BearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func writeUnauthorized(w http.ResponseWriter, r *http.Request, code, message string) {
	noStore(w)
	w.Header().Set("WWW-Authenticate", "Bearer")
	httpx.WriteError(w, r, http.StatusUnauthorized, code, message)
}

// Unauthorized writes 401 unauthorized with WWW-Authenticate.
func Unauthorized(w http.ResponseWriter, r *http.Request) {
	writeUnauthorized(w, r, httpx.CodeUnauthorized, "Missing or invalid token")
}

// RequestUser tells a middleware outside the router who the request turned out to be:
// the Principal lives in a context the middleware never sees.
type RequestUser struct{ UserID string }

type requestUserKey struct{}

// WithRequestUser returns ctx in which Require notes the user, and where to read it.
func WithRequestUser(ctx context.Context) (context.Context, *RequestUser) {
	u := &RequestUser{}
	return context.WithValue(ctx, requestUserKey{}, u), u
}

// SetRequestUser notes userID; for handlers that check a token themselves (heartbeat).
func SetRequestUser(ctx context.Context, userID string) {
	if u, ok := ctx.Value(requestUserKey{}).(*RequestUser); ok {
		u.UserID = userID
	}
}

// Require wraps next so it only runs for a valid access token and finds the
// Principal in its context. Otherwise it answers 401 token_expired (refresh and
// retry) or 401 unauthorized, both with WWW-Authenticate.
//
// "Interceptor" cho route cần đăng nhập. App phân biệt hai loại 401 bằng error.code:
//
//	token_expired -> gọi refresh rồi gửi lại request
//	unauthorized  -> xóa session trong máy, về màn đăng nhập
func Require(a Authenticator, log *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r.Context(), BearerToken(r))
		switch {
		case errors.Is(err, ErrTokenExpired):
			writeUnauthorized(w, r, httpx.CodeTokenExpired, "Access token expired")
			return
		case errors.Is(err, ErrUnauthorized):
			Unauthorized(w, r)
			return
		case err != nil:
			log.ErrorContext(r.Context(), "authenticate failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
			noStore(w)
			httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
			return
		}
		SetRequestUser(r.Context(), p.UserID)
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	}
}

// Optional is Require for routes that also answer anonymous callers: without an
// Authorization header next runs with no Principal; with one, the token must be
// valid (a bad or expired one is 401, so the app refreshes and retries).
//
// Cho endpoint "không đăng nhập cũng được": không gửi token thì là khách, đã gửi thì token phải đúng.
func Optional(a Authenticator, log *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	required := Require(a, log, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			next(w, r)
			return
		}
		required(w, r)
	}
}

// Principal is the authenticated caller, put in the request context.
//
// "Ai đang gọi". Lấy từ access token, handler đọc bằng PrincipalFrom(ctx). Không bao giờ lấy user id từ body / URL,
// vì client có thể gửi id của người khác.
type Principal struct {
	UserID    string
	SessionID string
}
