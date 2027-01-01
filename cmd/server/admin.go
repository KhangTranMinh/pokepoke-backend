package main

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// monitoring là số liệu của chính process này, để /admin hiển thị.
type monitoring struct {
	startedAt time.Time
	jobs      *jobstatus.Registry
	logs      *logbuf.Buffer
	traffic   *traffic.Recorder
}

// adminRoutes tạo dashboard web /admin cho người vận hành. Không có mật khẩu thì không đăng ký route nào (404).
func adminRoutes(cfg config.Config, s *services, m monitoring, logger *slog.Logger) ([]server.Route, error) {
	if cfg.AdminPasswordHash == "" {
		logger.Warn("ADMIN_PASSWORD_HASH not set: /admin is disabled (404)")
		return nil, nil
	}
	topics := make([]admin.Topic, len(cfg.PushTopics))
	for i, t := range cfg.PushTopics {
		topics[i] = admin.Topic{Name: t.Name, Interval: t.Interval}
	}
	dash, err := admin.NewHandler(admin.Config{
		Username: cfg.AdminUsername, PasswordHash: cfg.AdminPasswordHash, Staff: s.staff, TrustProxy: cfg.TrustedProxy,
		Env: cfg.Env, Version: version, BaseURL: cfg.PublicBaseURL, DBPath: cfg.DBPath,
		StartedAt: m.startedAt, Jobs: m.jobs, Logs: m.logs, Traffic: m.traffic,
		Machine: machine.Reader{DBPath: cfg.DBPath, BackupStatusFile: cfg.BackupStatusFile},
		Catalog: s.pokemon, Devices: s.heartbeat, PushHistory: s.pushHistory, Events: s.events,
		PushTopics: topics, Apps: s.apps, Flags: s.features,
		Accounts: s.accounts, Credits: s.credits, Cards: s.gateway, Transactions: s.payments, Subscriptions: s.payments,
		Quizzes: s.quizzes, Rewards: s.shop, Chatbot: s.chatbotEngine, ChatbotCost: cfg.ChatbotCreditCost, ChatbotStats: s.chatbot,
		Journeys: s.journeys, Segments: s.segments, Campaigns: s.campaigns,
		Clock: clock.RealClock{}, Log: logger,
	})
	if err != nil {
		return nil, fmt.Errorf("admin dashboard: %w", err)
	}
	logger.Info("admin dashboard enabled at /admin", "username", cfg.AdminUsername)
	return []server.Route{dash.Register}, nil
}
