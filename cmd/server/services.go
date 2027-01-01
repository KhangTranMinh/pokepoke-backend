package main

import (
	"context"
	"fmt"
	"log/slog"

	adminauth "github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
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
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/account"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/appearance"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/favourite"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/heartbeat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// services giữ mọi service đã nối xong. routes.go, jobs.go và admin.go lấy từ đây.
type services struct {
	// Người dùng
	auth       *auth.Service
	accounts   *account.Service // tìm và đếm tài khoản, cho /admin
	favourites *favourite.Service
	heartbeat  *heartbeat.Service
	looks      *appearance.Service

	// Nội dung
	pokemon       *pokemon.Service
	quizzes       *quiz.Service
	shop          *rewards.Service
	chatbotEngine *chatbot.Engine
	chatbot       *chatbot.Service

	// Tiền
	credits  *credit.Service
	gateway  *payment.VirtualGateway
	payments *payment.Service

	// CRM
	events      *events.Service
	journeys    *journey.Service
	segments    *segment.Service
	campaigns   *campaign.Service
	pushTokens  *push.Tokens
	pushHistory *push.History // lịch sử gửi, cho /admin
	sender      push.Sender

	// Phát hành
	apps     *appconfig.Service
	gate     *appconfig.Handler // endpoint GET /v1/app-config và middleware chặn bản app quá cũ (trả 426)
	features *flags.Service

	staff *adminauth.StaffAccounts // tài khoản theo khu của /admin
}

// newServices tạo từng service theo thứ tự phụ thuộc. Chuỗi phụ thuộc của mỗi tính năng đều giống nhau:
//
//	handler (nhận HTTP) -> service (nghiệp vụ) -> database (SQL)
//
// Tương đương: màn hình / ViewModel -> UseCase -> Repository + DAO.
func newServices(ctx context.Context, cfg config.Config, database *db.DB, logger *slog.Logger) (*services, error) {
	clk := clock.RealClock{}
	userAgent := "pokepoke-backend/" + version
	s := &services{}

	pokeClient, err := pokeapi.NewClient(cfg.PokeAPIBaseURL, pokeapi.WithUserAgent(userAgent))
	if err != nil {
		return nil, fmt.Errorf("pokeapi client: %w", err)
	}
	s.pokemon = pokemon.NewService(database, pokeClient, clk, cfg.PublicImageBaseURL, logger)

	// Sự kiện: POST /v1/events, và sự kiện server ghi cùng transaction (đăng ký, đăng nhập).
	s.events = events.NewService(database, clk)
	if s.auth, err = newAuth(cfg, database, s.events, logger); err != nil {
		return nil, err
	}
	s.accounts = account.NewService(database, clk)
	s.favourites = favourite.NewService(database, s.pokemon, clk)
	s.heartbeat = heartbeat.NewService(database, clk)
	s.staff = adminauth.NewStaffAccounts(database, cfg.AdminUsername, clk, logger)

	if s.apps, err = appconfig.NewService(ctx, database, clk, logger); err != nil {
		return nil, err
	}
	s.gate = appconfig.NewHandler(s.apps, logger)
	// Cờ bật/tắt tính năng: GET /v1/features, sửa ở /admin/release/flags.
	if s.features, err = flags.NewService(ctx, database, clk, logger); err != nil {
		return nil, err
	}

	// Sổ credit: chỉnh tay ở /admin/money/credit.
	s.credits = credit.NewService(database, cfg.CreditWelcome, clk, logger)
	// Cổng thanh toán giả lập (không có tiền thật): 8 thẻ ảo, xem và nạp ở /admin/money/cards.
	s.gateway = payment.NewVirtualGateway(database, clk, logger)
	// Thanh toán và gói: tạo trước quiz, kho quà và appearance vì chúng hỏi nó quyền lợi của gói.
	// Mã của trang /pay/{mã} suy ra từ khóa JWT đầu tiên.
	s.payments = payment.NewService(database, s.gateway, s.credits, s.events,
		payment.Config{BaseURL: cfg.PublicBaseURL, LinkSecret: cfg.JWTKeys[0].Secret}, clk, logger)

	// Không có IMAGE_DIR thì không tạo được quiz và quà: hai biến này phải là interface nil, không phải Store rỗng.
	var quizFiles quiz.Files
	var cardFiles rewards.Files
	if cfg.ImageDir != "" {
		store := images.Store{Dir: cfg.ImageDir}
		if err := store.EnsurePlaceholder(); err != nil {
			return nil, fmt.Errorf("image dir: %w", err)
		}
		quizFiles, cardFiles = store, store
	}
	s.quizzes = quiz.NewService(database, s.credits, s.events, s.payments, quizFiles, quiz.Config{
		DailyLimit: cfg.QuizDailyLimit, Credit: cfg.QuizCredit, RetryCredit: cfg.QuizRetryCredit,
		ImageBaseURL: cfg.PublicImageBaseURL,
	}, clk, logger)
	// Kho quà: tạo và chỉnh quà ở /admin/operations/rewards. Thẻ và ảnh lấy từ TCGdex.
	s.shop = rewards.NewService(database, s.credits, s.events, s.payments, tcgdex.NewClient(userAgent),
		cardFiles, cfg.PublicImageBaseURL, clk, logger)
	s.looks = appearance.NewService(database, s.payments, cfg.PublicImageBaseURL, clk)

	// Chatbot theo mẫu câu, thử câu ở /admin/operations/chatbot. File rule sai cấu trúc thì server không khởi động.
	if s.chatbotEngine, err = chatbot.NewEngine(database, clk, cfg.PublicImageBaseURL, nil, logger); err != nil {
		return nil, err
	}
	s.chatbot = chatbot.NewService(s.chatbotEngine, database, s.credits, s.events, cfg.ChatbotCreditCost, clk)

	if err := s.addCRM(ctx, cfg, database, logger); err != nil {
		return nil, err
	}
	return s, nil
}

// newAuth tạo service đăng nhập; Google chỉ bật khi có GOOGLE_CLIENT_IDS.
func newAuth(cfg config.Config, database *db.DB, activity auth.ActivityLog, logger *slog.Logger) (*auth.Service, error) {
	keys := make([]auth.SigningKey, len(cfg.JWTKeys))
	for i, k := range cfg.JWTKeys {
		keys[i] = auth.SigningKey{ID: k.ID, Secret: k.Secret}
	}
	// tokens ký và kiểm access token (JWT). auth.Service dùng nó cho mọi việc đăng nhập.
	tokens, err := auth.NewJWTIssuer(keys, cfg.PublicBaseURL, cfg.AccessTokenTTL, clock.RealClock{})
	if err != nil {
		return nil, err
	}
	svc := auth.NewService(database, tokens, clock.RealClock{}, logger)
	svc.EnableActivityLog(activity)
	if len(cfg.GoogleClientIDs) > 0 {
		svc.EnableGoogle(&auth.IDTokenVerifier{ClientIDs: cfg.GoogleClientIDs}, database)
	} else {
		logger.Warn("GOOGLE_CLIENT_IDS not set: POST /v1/auth/google answers 503")
	}
	return svc, nil
}

// addCRM tạo phần CRM: hành trình, nhóm user, chiến dịch (sửa ở /admin/crm/campaigns) và push.
func (s *services) addCRM(ctx context.Context, cfg config.Config, database *db.DB, logger *slog.Logger) error {
	clk := clock.RealClock{}
	var err error
	s.journeys = journey.NewService(database, clk)
	// Nhóm đang được chiến dịch dùng thì không xóa được.
	s.segments = segment.NewService(database, clk, segment.WithUsage(campaign.SegmentUsage))
	if s.campaigns, err = campaign.NewService(ctx, database, s.segments, s.events, clk, logger); err != nil {
		return err
	}
	// Sự kiện của một request có thể tạo tin ngay (chờ 0 phút).
	s.events.Listen(s.campaigns.OnEvent)
	s.events.OnPushOpened(s.campaigns.PushOpened)
	s.pushTokens = push.NewTokens(database, clk)
	s.pushHistory = push.NewHistory(database, clk)
	// Không có cấu hình FCM (local, CI): sender chỉ ghi log. Có PUSH_TOPICS thì FCM bắt buộc phải chạy được.
	s.sender, err = pushSender(ctx, cfg, logger)
	return err
}
