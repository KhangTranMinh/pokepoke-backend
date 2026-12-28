// Command server is the Poke Poke backend. It only wires dependencies.
package main

// ĐỌC FILE NÀY ĐẦU TIÊN. Hướng dẫn đọc code cho dev mobile: docs/code-tour.md.
//
// Với app Android, file này giống Application.onCreate() + các Hilt @Module gộp lại: tạo từng
// đối tượng rồi truyền vào nhau qua constructor. Project không dùng thư viện DI, mọi thứ nối bằng tay ở đây.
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

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chatbot"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/appearance"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/favourite"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/heartbeat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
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

	// Every log line also goes to an in-memory ring buffer for /admin/logs.
	logs := logbuf.New(logbuf.DefaultCapacity)
	logger := slog.New(logbuf.NewHandler(slog.NewJSONHandler(os.Stdout, nil), logs)).With("env", cfg.Env)
	slog.SetDefault(logger)
	startedAt := time.Now()
	jobs := jobstatus.New(clock.System{})
	// Request statistics of the last 24 h, shown at /admin/traffic.
	requests := traffic.New(clock.System{})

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

	// Từ đây là phần "nối dây". Chuỗi phụ thuộc của mỗi tính năng đều giống nhau:
	//   handler (nhận HTTP) -> service (nghiệp vụ) -> database (SQL)
	// Tương đương: màn hình / ViewModel -> UseCase -> Repository + DAO.
	pokeClient, err := pokeapi.New(cfg.PokeAPIBaseURL, pokeapi.WithUserAgent("pokepoke-backend/"+version))
	if err != nil {
		return fmt.Errorf("pokeapi client: %w", err)
	}
	pokemonSvc := pokemon.NewService(database, pokeClient, clock.System{}, cfg.PublicImageBaseURL, logger)
	// Stops background detail refreshes; deferred after the database close so
	// it runs before it.
	defer pokemonSvc.Close()
	pokemonHandler := pokemon.NewHandler(pokemonSvc, logger)

	// The sync job runs beside the HTTP server (ready stays 503 until the first
	// sync succeeds). It is stopped and awaited before the database is closed.
	//
	// `go func() {...}()` chạy một goroutine, gần giống scope.launch { }.
	// jobDone là channel dùng làm tín hiệu "job đã xong": close(jobDone) báo xong, <-jobDone đứng chờ
	// (như job.join()). Mẫu này lặp lại cho mọi job bên dưới: stopJob() yêu cầu dừng, rồi chờ dừng hẳn.
	jobCtx, stopJob := context.WithCancel(ctx)
	jobDone := make(chan struct{})
	go func() {
		defer close(jobDone)
		if !cfg.SyncEnabled {
			logger.Info("catalog sync disabled (SYNC_ENABLED=false)")
			return
		}
		(&pokemon.Job{
			Syncer:        pokemonSvc,
			Interval:      pokemon.DefaultSyncInterval,
			RetryInterval: pokemon.DefaultRetryInterval,
			Log:           logger,
			Warmer:        pokemonSvc,
			Status:        jobs,
		}).Run(jobCtx)
	}()
	defer func() {
		stopJob()
		<-jobDone
	}()

	// Image cache: placeholder at startup, then the download job (stopped and
	// awaited before the database closes, like the sync job).
	//
	// routes gom các hàm Register của từng tính năng; server.NewHandlerWith sẽ gọi hết ở cuối.
	var routes []server.Route
	keys := make([]auth.SigningKey, len(cfg.JWTKeys))
	for i, k := range cfg.JWTKeys {
		keys[i] = auth.SigningKey{ID: k.ID, Secret: k.Secret}
	}
	// tokens ký và kiểm access token (JWT). authSvc dùng nó cho mọi việc đăng nhập.
	tokens, err := auth.NewJWTIssuer(keys, cfg.PublicBaseURL, cfg.AccessTokenTTL, clock.System{})
	if err != nil {
		return err
	}
	authSvc := auth.NewService(database, tokens, clock.System{}, logger)
	// Sự kiện: POST /v1/events, và sự kiện server ghi cùng transaction (đăng ký, đăng nhập).
	eventSvc := events.NewService(database, clock.System{})
	authSvc.EnableActivityLog(eventSvc)
	if len(cfg.GoogleClientIDs) > 0 {
		authSvc.EnableGoogle(&auth.IDTokenVerifier{ClientIDs: cfg.GoogleClientIDs}, database)
	} else {
		logger.Warn("GOOGLE_CLIENT_IDS not set: POST /v1/auth/google answers 503")
	}
	favSvc := favourite.NewService(database, pokemonSvc, clock.System{})
	hbSvc := heartbeat.NewService(database, clock.System{})
	routes = append(routes, pokemonHandler.Register, auth.NewHandler(authSvc, logger).Register, favourite.NewHandler(favSvc, authSvc, logger).Register,
		heartbeat.NewHandler(hbSvc, authSvc, logger).Register)
	apps, err := appconfig.NewService(ctx, database, clock.System{}, logger)
	if err != nil {
		return err
	}
	// gate có hai vai: endpoint GET /v1/app-config và middleware chặn bản app quá cũ (trả 426).
	gate := appconfig.NewHandler(apps, logger)
	routes = append(routes, gate.Register)
	// Cờ bật/tắt tính năng: GET /v1/features, sửa ở /admin/features.
	features, err := flags.NewService(ctx, database, clock.System{}, logger)
	if err != nil {
		return err
	}
	routes = append(routes, flags.NewHandler(features, authSvc, logger).Register)
	routes = append(routes, events.NewHandler(eventSvc, authSvc, features, logger).Register)
	// Sổ credit: GET /v1/me/credit*, chỉnh tay ở /admin/credit.
	credits := credit.NewService(database, cfg.CreditWelcome, clock.System{}, logger)
	routes = append(routes, credit.NewHandler(credits, authSvc, logger).Register)
	// Cổng thanh toán giả lập (không có tiền thật): 8 thẻ ảo, xem và nạp ở /admin/cards.
	gateway := payment.NewFake(database, clock.System{}, logger)
	// Thanh toán và gói (tạo trước quiz, kho quà và appearance vì chúng hỏi nó quyền lợi của gói): GET /v1/payments/products, POST / GET /v1/payments/orders, /v1/payments/subscription* và trang /pay/{mã}. Mã của trang suy ra từ khóa JWT đầu tiên.
	payments := payment.NewService(database, gateway, credits, eventSvc,
		payment.Config{BaseURL: cfg.PublicBaseURL, LinkSecret: cfg.JWTKeys[0].Secret}, clock.System{}, logger)
	// Ngoài prod, trang trả tiền cho chọn thẻ thử để khỏi gõ tay.
	var testCards payment.TestCards
	if cfg.Env != config.EnvProd {
		testCards = gateway
	}
	// Quiz: GET /v1/quizzes/random, POST .../answer. Không có IMAGE_DIR thì không tạo được quiz.
	var quizFiles quiz.Files
	if cfg.ImageDir != "" {
		quizFiles = images.Store{Dir: cfg.ImageDir}
	}
	quizzes := quiz.NewService(database, credits, eventSvc, payments, quizFiles, quiz.Config{
		DailyLimit: cfg.QuizDailyLimit, Credit: cfg.QuizCredit, RetryCredit: cfg.QuizRetryCredit,
		ImageBaseURL: cfg.PublicImageBaseURL,
	}, clock.System{}, logger)
	routes = append(routes, quiz.NewHandler(quizzes, authSvc, features, logger).Register)
	// Chatbot theo mẫu câu: GET /v1/chatbot/intro, POST /v1/chatbot, thử câu ở /admin/chatbot. File rule sai cấu trúc thì
	// server không khởi động.
	chatbotEngine, err := chatbot.NewEngine(database, clock.System{}, cfg.PublicImageBaseURL, nil, logger)
	if err != nil {
		return err
	}
	chatbotSvc := chatbot.NewService(chatbotEngine, database, credits, eventSvc, cfg.ChatbotCreditCost, clock.System{})
	routes = append(routes, chatbot.NewHandler(chatbotSvc, authSvc, features, logger).Register)
	// Kho quà: GET /v1/rewards, giỏ, checkout, bộ sưu tập; tạo và chỉnh quà ở /admin/rewards. Thẻ và ảnh lấy từ TCGdex.
	var cardFiles rewards.Files
	if cfg.ImageDir != "" {
		cardFiles = images.Store{Dir: cfg.ImageDir}
	}
	shop := rewards.NewService(database, credits, eventSvc, payments, tcgdex.New("pokepoke-backend/"+version),
		cardFiles, cfg.PublicImageBaseURL, clock.System{}, logger)
	routes = append(routes, rewards.NewHandler(shop, authSvc, features, logger).Register)
	// Avatar, khung, giao diện, icon: GET / PUT /v1/me/appearance.
	looks := appearance.NewService(database, payments, cfg.PublicImageBaseURL, clock.System{})
	routes = append(routes, appearance.NewHandler(looks, authSvc, features, logger).Register)
	routes = append(routes, payment.NewHandler(payments, authSvc, features, logger).Register,
		payment.NewPage(payments, testCards, cfg.TrustedProxy, clock.System{}, logger).Register)
	// Job 5 giây: hoàn tất thẻ xử lý chậm, đóng thanh toán quá 15 phút.
	payJob := &payment.Job{Service: payments, Interval: payment.DefaultJobInterval, Log: logger, Status: jobs}
	payDone := make(chan struct{})
	go func() { defer close(payDone); payJob.Run(jobCtx) }()
	defer func() {
		stopJob()
		<-payDone
	}()
	// Job 10 giây: gia hạn hoặc kết thúc gói đến hạn (tài khoản test có kỳ 3 phút).
	renewJob := &payment.RenewalJob{Service: payments, Interval: payment.DefaultRenewalInterval, Log: logger, Status: jobs}
	renewDone := make(chan struct{})
	go func() { defer close(renewDone); renewJob.Run(jobCtx) }()
	defer func() {
		stopJob()
		<-renewDone
	}()
	// Job dọn dữ liệu hết hạn, mỗi ngày một lần: phiên đăng nhập cũ, thiết bị im lặng, sự kiện quá 90 ngày và câu trả lời chatbot quá 24 giờ.
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		(&auth.CleanupJob{
			Cleaner:  authSvc,
			Extra:    []auth.ExtraCleanup{{Name: "heartbeat", Cleaner: hbSvc}, {Name: "events", Cleaner: eventSvc}, {Name: "chatbot replies", Cleaner: chatbotSvc}},
			Interval: auth.DefaultCleanupInterval,
			Log:      logger,
			Status:   jobs,
		}).Run(jobCtx)
	}()
	defer func() {
		stopJob()
		<-cleanupDone
	}()
	if cfg.ImageDir != "" {
		store := images.Store{Dir: cfg.ImageDir}
		if err := store.EnsurePlaceholder(); err != nil {
			return fmt.Errorf("image dir: %w", err)
		}
		imgJob := &images.Job{
			Repo:   database,
			Source: images.HTTPSource{UA: "pokepoke-backend/" + version},
			Files:  store,
			Idle:   time.Minute,
			Retry:  5 * time.Minute,
			Log:    logger,
			Status: jobs,
		}
		imgDone := make(chan struct{})
		go func() { defer close(imgDone); imgJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-imgDone
		}()
		// Vẽ lại bóng đen còn thiếu file (vd. sau khi restore DB: backup không gồm ảnh).
		quizJob := &quiz.SilhouetteJob{Service: quizzes, Interval: quiz.DefaultJobInterval, Log: logger, Status: jobs}
		quizDone := make(chan struct{})
		go func() { defer close(quizDone); quizJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-quizDone
		}()
		// Tải lại ảnh thẻ còn thiếu (cũng là trường hợp sau restore).
		cardJob := &rewards.ImageJob{Service: shop, Interval: rewards.DefaultJobInterval, Log: logger, Status: jobs}
		cardDone := make(chan struct{})
		go func() { defer close(cardDone); cardJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-cardDone
		}()
		if cfg.ServeImages {
			routes = append(routes, func(mux *http.ServeMux) { images.Register(mux, cfg.ImageDir) })
		}
	} else {
		logger.Info("image cache disabled (IMAGE_DIR not set): responses use the placeholder URL")
	}

	// Chiến dịch CRM: GET / POST /v1/me/inapp-messages*, message-preferences, header X-InApp-Pending, và job 30 giây.
	// Sửa ở /admin/campaigns. Nhóm đang được chiến dịch dùng thì không xóa được.
	segments := segment.NewService(database, clock.System{}, segment.WithUsage(campaign.SegmentUsage))
	campaigns, err := campaign.NewService(ctx, database, segments, eventSvc, clock.System{}, logger)
	if err != nil {
		return err
	}
	// Sự kiện của một request có thể tạo tin ngay (chờ 0 phút).
	eventSvc.Listen(campaigns.Noted)
	eventSvc.OnPushOpened(campaigns.PushOpened)
	routes = append(routes, campaign.NewHandler(campaigns, authSvc, features, logger).Register,
		push.NewHandler(push.NewTokens(database, clock.System{}), authSvc, logger).Register)
	campaignJob := &campaign.Job{Service: campaigns, Interval: campaign.DefaultJobInterval, Log: logger, Status: jobs}
	campaignDone := make(chan struct{})
	go func() { defer close(campaignDone); campaignJob.Run(jobCtx) }()
	defer func() {
		stopJob()
		<-campaignDone
	}()

	// Không có cấu hình FCM (local, CI): sender chỉ ghi log. Có PUSH_TOPICS thì FCM bắt buộc phải chạy được.
	sender, err := pushSender(ctx, cfg, logger)
	if err != nil {
		return err
	}
	userPush := &campaign.PushJob{Service: campaigns, Sender: sender, Interval: campaign.DefaultJobInterval, Log: logger, Status: jobs}
	userPushDone := make(chan struct{})
	go func() { defer close(userPushDone); userPush.Run(jobCtx) }()
	defer func() {
		stopJob()
		<-userPushDone
	}()

	// Push topic chỉ bật khi env có PUSH_TOPICS; chạy local mặc định là tắt.
	if len(cfg.PushTopics) > 0 {
		topics := make([]push.Topic, len(cfg.PushTopics))
		for i, t := range cfg.PushTopics {
			topics[i] = push.Topic{Name: t.Name, Interval: t.Interval}
		}
		pushJob := &push.RandomPokemonJob{
			Repo: database, Sender: sender, Clock: clock.System{}, Topics: topics,
			ImageBaseURL: cfg.PublicImageBaseURL, Log: logger, Status: jobs,
		}
		pushDone := make(chan struct{})
		go func() { defer close(pushDone); pushJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-pushDone
		}()
		logger.Info("push enabled", "topics", len(topics), "project", cfg.FCMProjectID)
	} else {
		logger.Info("push disabled (PUSH_TOPICS not set)")
	}

	// Dashboard web /admin cho người vận hành. Không có mật khẩu thì không đăng ký route nào (404).
	if cfg.AdminPasswordHash != "" {
		adminTopics := make([]admin.Topic, len(cfg.PushTopics))
		for i, t := range cfg.PushTopics {
			adminTopics[i] = admin.Topic{Name: t.Name, Interval: t.Interval}
		}
		dash, err := admin.New(admin.Config{
			Username: cfg.AdminUsername, PasswordHash: cfg.AdminPasswordHash,
			Env: cfg.Env, Version: version, BaseURL: cfg.PublicBaseURL, DBPath: cfg.DBPath,
			StartedAt: startedAt, PushTopics: adminTopics, Apps: apps, Flags: features, Credits: credits, Quizzes: quizzes, Rewards: shop, Cards: gateway, Transactions: payments, Subscriptions: payments, Chatbot: chatbotEngine, ChatbotCost: cfg.ChatbotCreditCost, TrustProxy: cfg.TrustedProxy,
			Source: database, Journeys: journey.NewService(database, clock.System{}), Segments: segments, Campaigns: campaigns, Jobs: jobs, Logs: logs, Traffic: requests,
			Machine: machine.System{DBPath: cfg.DBPath, BackupStatusFile: cfg.BackupStatusFile}, Clock: clock.System{}, Log: logger,
		})
		if err != nil {
			return fmt.Errorf("admin dashboard: %w", err)
		}
		routes = append(routes, dash.Register)
		logger.Info("admin dashboard enabled at /admin", "username", cfg.AdminUsername)
	} else {
		logger.Warn("ADMIN_PASSWORD_HASH not set: /admin is disabled (404)")
	}

	limiter := &httpx.RateLimiter{TrustProxy: cfg.TrustedProxy, Clock: clock.System{}}

	// Mở cổng TCP. Trên VPS chỉ nghe ở 127.0.0.1: bên ngoài không gọi thẳng được, phải đi qua Caddy (HTTPS).
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	logger.Info("starting", "version", version, "addr", ln.Addr().String())

	// Dòng này CHẶN tới khi server dừng. Khi nó trả về, các defer phía trên chạy: dừng job rồi đóng DB.
	// Thứ tự middleware thêm vào: đếm request -> giới hạn tần suất -> chặn app cũ -> header tin chờ -> router.
	if err := server.Serve(ctx, ln, server.NewHandlerWith(logger, database, []func(http.Handler) http.Handler{requests.Middleware, limiter.Middleware, gate.Middleware, campaigns.Middleware(features)}, routes...), server.ShutdownTimeout, logger); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}

// pushSender talks to FCM when FCM_PROJECT_ID and its key are there. Without
// them the process still runs and only logs what it would have sent, unless
// PUSH_TOPICS asks for real pushes.
func pushSender(ctx context.Context, cfg config.Config, logger *slog.Logger) (push.Sender, error) {
	if cfg.FCMProjectID != "" {
		creds, err := push.CredentialOptions(cfg.FCMCredentialsFile, os.Getenv("CREDENTIALS_DIRECTORY"))
		if err == nil {
			return push.NewFCMSender(ctx, cfg.FCMProjectID, creds...)
		}
		if len(cfg.PushTopics) > 0 {
			return nil, err
		}
		logger.Warn("FCM not usable: campaign pushes are only logged", "error", err)
		return push.LogSender{Log: logger}, nil
	}
	logger.Info("FCM not configured: campaign pushes are only logged")
	return push.LogSender{Log: logger}, nil
}
