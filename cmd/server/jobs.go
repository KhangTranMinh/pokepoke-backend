package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// job là một việc chạy nền: Run chỉ trả về khi ctx bị hủy.
type job interface{ Run(ctx context.Context) }

// jobGroup chạy mỗi job trong một goroutine (gần giống scope.launch { }) và dừng tất cả cùng lúc.
type jobGroup struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func runJobs(ctx context.Context, jobs []job) *jobGroup {
	ctx, cancel := context.WithCancel(ctx)
	g := &jobGroup{cancel: cancel}
	for _, j := range jobs {
		g.wg.Go(func() { j.Run(ctx) })
	}
	return g
}

// stop yêu cầu mọi job dừng rồi chờ chúng dừng hẳn (như job.cancelAndJoin()). Phải gọi trước khi đóng DB.
func (g *jobGroup) stop() {
	g.cancel()
	g.wg.Wait()
}

func startJobs(ctx context.Context, cfg config.Config, database *db.DB, s *services, status *jobstatus.Registry, logger *slog.Logger) *jobGroup {
	return runJobs(ctx, backgroundJobs(cfg, database, s, status, logger))
}

// backgroundJobs liệt kê các job của env này. Thêm job mới thì thêm ở đây.
func backgroundJobs(cfg config.Config, database *db.DB, s *services, status *jobstatus.Registry, logger *slog.Logger) []job {
	jobs := []job{
		// 5 giây: hoàn tất thẻ xử lý chậm, đóng thanh toán quá 15 phút.
		&payment.PendingJob{Service: s.payments, Interval: payment.DefaultJobInterval, Log: logger, Status: status},
		// 10 giây: gia hạn hoặc kết thúc gói đến hạn (tài khoản test có kỳ 3 phút).
		&payment.RenewalJob{Service: s.payments, Interval: payment.DefaultRenewalInterval, Log: logger, Status: status},
		// Mỗi ngày: dọn phiên đăng nhập cũ, thiết bị im lặng, sự kiện quá 90 ngày và câu trả lời chatbot quá 24 giờ.
		&auth.CleanupJob{
			Cleaner:  s.auth,
			Extra:    []auth.ExtraCleanup{{Name: "heartbeat", Cleaner: s.heartbeat}, {Name: "events", Cleaner: s.events}, {Name: "chatbot replies", Cleaner: s.chatbot}},
			Interval: auth.DefaultCleanupInterval,
			Log:      logger,
			Status:   status,
		},
		// 30 giây: tạo tin của chiến dịch, và gửi push cho từng user.
		&campaign.EnrollJob{Service: s.campaigns, Interval: campaign.DefaultJobInterval, Log: logger, Status: status},
		&campaign.PushJob{Service: s.campaigns, Sender: s.sender, Interval: campaign.DefaultJobInterval, Log: logger, Status: status},
	}

	// Đồng bộ danh mục từ PokeAPI; /health/ready trả 503 tới khi lần đồng bộ đầu tiên thành công.
	if cfg.SyncEnabled {
		jobs = append(jobs, &pokemon.SyncJob{
			Syncer:        s.pokemon,
			Interval:      pokemon.DefaultSyncInterval,
			RetryInterval: pokemon.DefaultRetryInterval,
			Log:           logger,
			Warmer:        s.pokemon,
			Status:        status,
		})
	} else {
		logger.Info("catalog sync disabled (SYNC_ENABLED=false)")
	}

	if cfg.ImageDir != "" {
		jobs = append(jobs,
			// Tải artwork và tạo thumbnail.
			&images.DownloadJob{
				Repo:   database,
				Source: images.HTTPSource{UA: "pokepoke-backend/" + version},
				Files:  images.Store{Dir: cfg.ImageDir},
				Idle:   time.Minute,
				Retry:  5 * time.Minute,
				Log:    logger,
				Status: status,
			},
			// Vẽ lại bóng đen còn thiếu file (vd. sau khi restore DB: backup không gồm ảnh).
			&quiz.SilhouetteJob{Service: s.quizzes, Interval: quiz.DefaultJobInterval, Log: logger, Status: status},
			// Tải lại ảnh thẻ còn thiếu (cũng là trường hợp sau restore).
			&rewards.ImageJob{Service: s.shop, Interval: rewards.DefaultJobInterval, Log: logger, Status: status},
		)
	} else {
		logger.Info("image cache disabled (IMAGE_DIR not set): responses use the placeholder URL")
	}

	// Push topic chỉ bật khi env có PUSH_TOPICS; chạy local mặc định là tắt.
	if len(cfg.PushTopics) > 0 {
		topics := make([]push.Topic, len(cfg.PushTopics))
		for i, t := range cfg.PushTopics {
			topics[i] = push.Topic{Name: t.Name, Interval: t.Interval}
		}
		jobs = append(jobs, &push.RandomPokemonJob{
			Repo: database, Sender: s.sender, Clock: clock.RealClock{}, Topics: topics,
			ImageBaseURL: cfg.PublicImageBaseURL, Log: logger, Status: status,
		})
		logger.Info("push enabled", "topics", len(topics), "project", cfg.FCMProjectID)
	} else {
		logger.Info("push disabled (PUSH_TOPICS not set)")
	}
	return jobs
}
