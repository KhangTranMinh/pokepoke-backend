// Command server is the Poke Poke backend. It only wires dependencies.
package main

// ĐỌC FILE NÀY ĐẦU TIÊN. Hướng dẫn đọc code cho dev mobile: docs/code-tour.md.
//
// Với app Android, thư mục này giống Application.onCreate() + các Hilt @Module: tạo từng đối tượng rồi truyền vào
// nhau qua constructor. Project không dùng thư viện DI, mọi thứ nối bằng tay, mỗi file một việc:
//   main.go      trình tự khởi động và tắt (file này)
//   services.go  tạo service của từng tính năng và nối chúng với nhau
//   routes.go    đăng ký endpoint
//   jobs.go      các job nền
//   admin.go     trang /admin
//   push.go      chọn cách gửi push (FCM hay chỉ ghi log)
//
// Khác app mobile: process này chạy liên tục nhiều ngày, phục vụ nhiều người cùng lúc. Vì vậy run() có ba phần:
//   1. Dựng: đọc cấu hình -> mở DB + migrate -> tạo service / handler.
//   2. Chạy: các job nền (goroutine) chạy song song với HTTP server.
//   3. Tắt: nhận SIGTERM (lúc deploy bản mới) -> ngừng nhận request -> dừng job -> đóng DB.

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// version is set at build time: -ldflags "-X main.version=<v>".
//
// Giống BuildConfig.VERSION_NAME: giá trị được nhét vào lúc build, không sửa tay ở đây.
var version = "dev"

// main chỉ gọi run() rồi đổi lỗi thành exit code. Tách ra vì os.Exit bỏ qua mọi defer:
// nếu gọi os.Exit ngay trong run() thì DB sẽ không được đóng.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	// Go không có exception: hàm trả thêm giá trị `error`, người gọi tự kiểm `if err != nil`.
	// Cấu hình sai thì thoát ngay, không chạy với cấu hình thiếu.
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	// Every log line also goes to an in-memory ring buffer for /admin/monitor/logs.
	logs := logbuf.NewBuffer(logbuf.DefaultCapacity)
	logger := slog.New(logbuf.NewHandler(slog.NewJSONHandler(os.Stdout, nil), logs)).With("env", cfg.Env)
	slog.SetDefault(logger)
	startedAt := time.Now()
	jobs := jobstatus.NewRegistry(clock.RealClock{})
	// Request statistics of the last 24 h, shown at /admin/monitor/traffic.
	requests := traffic.NewRecorder(clock.RealClock{})

	// ctx (context) gần giống CoroutineScope: truyền xuống mọi hàm có I/O, hủy nó thì mọi việc bên dưới dừng.
	// ctx này bị hủy khi hệ điều hành gửi SIGTERM (systemd dừng / restart service) hoặc SIGINT (Ctrl+C).
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// defer = "chạy khi hàm run() kết thúc". Nhiều defer chạy theo thứ tự NGƯỢC (khai báo sau chạy trước).
	// DB mở trước các service và job nên được đóng sau chúng, khi không còn ai dùng nữa.
	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	// Closed last: after the HTTP server has drained in-flight requests.
	defer func() {
		if err := database.Close(); err != nil {
			logger.Error("close database", "error", err)
		}
	}()
	// Giống Room Migration: chạy các file internal/platform/db/migrations/*.sql chưa chạy.
	if err := database.Migrate(ctx); err != nil {
		return err
	}

	// Tạo service (services.go), rồi gom endpoint của chúng (routes.go, admin.go).
	svc, err := newServices(ctx, cfg, database, logger)
	if err != nil {
		return err
	}
	// Stops background detail refreshes; deferred after the database close so
	// it runs before it.
	defer svc.pokemon.Close()
	routes := featureRoutes(cfg, svc, logger)
	dash, err := adminRoutes(cfg, database, svc, monitoring{startedAt: startedAt, jobs: jobs, logs: logs, traffic: requests}, logger)
	if err != nil {
		return err
	}
	routes = append(routes, dash...)

	// Job nền chạy song song với HTTP server (jobs.go), chỉ bắt đầu khi mọi thứ đã nối xong. stop() yêu cầu dừng rồi
	// chờ dừng hẳn, trước khi DB đóng.
	background := startJobs(ctx, cfg, database, svc, jobs, logger)
	defer background.stop()

	limiter := &httpx.RateLimiter{TrustProxy: cfg.TrustedProxy, Clock: clock.RealClock{}}

	// Mở cổng TCP. Trên VPS chỉ nghe ở 127.0.0.1: bên ngoài không gọi thẳng được, phải đi qua Caddy (HTTPS).
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	logger.Info("starting", "version", version, "addr", ln.Addr().String())

	// Dòng này CHẶN tới khi server dừng. Khi nó trả về, các defer phía trên chạy: dừng job rồi đóng DB.
	// Thứ tự middleware thêm vào: đếm request -> giới hạn tần suất -> chặn app cũ -> header tin chờ -> router.
	if err := server.Serve(ctx, ln, server.NewHandlerWith(logger, database, []func(http.Handler) http.Handler{requests.Middleware, limiter.Middleware, svc.gate.Middleware, svc.campaigns.Middleware(svc.features)}, routes...), server.ShutdownTimeout, logger); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}
