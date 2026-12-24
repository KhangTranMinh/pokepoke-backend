// Package server builds the HTTP handler and runs it with graceful shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// ShutdownTimeout is the maximum time to drain in-flight requests on SIGTERM.
const ShutdownTimeout = 10 * time.Second

// CatalogChecker reports whether the database is reachable and the Pokémon
// catalog has been synced at least once (implemented by *db.DB).
type CatalogChecker interface {
	CatalogSynced(ctx context.Context) (bool, error)
}

// readyHandler answers /health/ready: 200 when the DB works and the catalog
// is synced, otherwise 503 not_ready (DB errors are logged, never returned).
//
// Hai câu hỏi sức khỏe khác nhau:
//
//	/health/live  = process còn sống không? (luôn 200 nếu trả lời được)
//	/health/ready = đã phục vụ được chưa? (DB đọc được VÀ đã có danh sách Pokémon)
//
// Lần chạy đầu tiên, ready trả 503 vài giây cho tới khi sync xong từ PokeAPI.
func readyHandler(logger *slog.Logger, catalog CatalogChecker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		synced, err := catalog.CatalogSynced(r.Context())
		if err != nil {
			logger.ErrorContext(r.Context(), "readiness check failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		}
		if err != nil || !synced {
			httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Service is not ready yet")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// Route registers feature routes on the mux (e.g. (*pokemon.Handler).Register).
//
// Nhìn từ Android: Retrofit khai báo endpoint để GỌI, còn ở đây khai báo endpoint để PHỤC VỤ.
// mux (router) giữ bảng "GET /v1/pokemon/{id}" -> hàm xử lý.
type Route func(mux *http.ServeMux)

// NewHandler returns the router wrapped in the standard middleware chain
// (request id → logging → recover → body limit).
func NewHandler(logger *slog.Logger, catalog CatalogChecker, routes ...Route) http.Handler {
	return NewHandlerWith(logger, catalog, nil, routes...)
}

// NewHandlerWith is NewHandler with extra middleware (e.g. the rate limiter)
// run inside request id / logging / recover / body limit, so rejected
// requests are still logged and carry a request id.
func NewHandlerWith(logger *slog.Logger, catalog CatalogChecker, extra []func(http.Handler) http.Handler, routes ...Route) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /health/ready", readyHandler(logger, catalog))
	for _, register := range routes {
		register(mux)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Not found")
	})
	// Middleware = interceptor của OkHttp nhưng ở phía server: mỗi lớp bọc lớp bên trong, có thể
	// trả lời luôn (429, 426...) mà không gọi tiếp. Thứ tự từ ngoài vào trong:
	//   RequestID -> Logging -> Recover -> BodyLimit -> [extra: traffic, rate limit, chặn app cũ] -> router
	// Đăng nhập không nằm ở đây: route nào cần thì tự bọc bằng auth.Require.
	mws := append([]func(http.Handler) http.Handler{
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
		httpx.BodyLimit(httpx.MaxBodyBytes),
	}, extra...)
	return httpx.Chain(mux, mws...)
}

// Serve serves h on ln until ctx is cancelled, then shuts down gracefully,
// waiting at most timeout for in-flight requests.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, timeout time.Duration, logger *slog.Logger) error {
	// Timeout bắt buộc phải có ở server: thiếu nó, một client mạng chậm (hoặc cố ý) giữ kết nối mãi mãi.
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Mỗi request được net/http chạy trong một goroutine riêng, nên handler viết code tuần tự,
	// chặn bình thường (không suspend, không callback). Hệ quả: dữ liệu dùng chung phải có khóa.
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	// select chờ cái nào tới trước: server lỗi, hoặc ctx bị hủy (nhận SIGTERM).
	select {
	case err := <-errCh:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	// Graceful shutdown: ngừng nhận kết nối mới, chờ request đang chạy xong (tối đa timeout).
	// Dùng context.Background() vì ctx đã bị hủy rồi.
	logger.Info("shutting down", "timeout", timeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close() // force-close what is left; the shutdown error is what matters
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
