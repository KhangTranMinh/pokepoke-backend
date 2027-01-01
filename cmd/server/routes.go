package main

import (
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chatbot"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/appearance"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/favourite"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/heartbeat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// featureRoutes gom các hàm Register của từng tính năng; server.NewHandlerWith gọi hết. Thêm tính năng mới thì thêm một dòng ở đây.
func featureRoutes(cfg config.Config, s *services, logger *slog.Logger) []server.Route {
	// Ngoài prod, trang trả tiền cho chọn thẻ thử để khỏi gõ tay.
	var testCards payment.TestCards
	if cfg.Env != config.EnvProd {
		testCards = s.gateway
	}
	routes := []server.Route{
		// /v1/pokemon*
		pokemon.NewHandler(s.pokemon, logger).Register,
		// /v1/auth/*, /v1/me
		auth.NewHandler(s.auth, logger).Register,
		favourite.NewHandler(s.favourites, s.auth, logger).Register,
		heartbeat.NewHandler(s.heartbeat, s.auth, logger).Register,
		// GET /v1/app-config
		s.gate.Register,
		// GET /v1/features
		flags.NewHandler(s.features, s.auth, logger).Register,
		// POST /v1/events
		events.NewHandler(s.events, s.auth, s.features, logger).Register,
		// GET /v1/me/credit*
		credit.NewHandler(s.credits, s.auth, logger).Register,
		// GET /v1/quizzes/random, POST .../answer
		quiz.NewHandler(s.quizzes, s.auth, s.features, logger).Register,
		// GET /v1/chatbot/intro, POST /v1/chatbot
		chatbot.NewHandler(s.chatbot, s.auth, s.features, logger).Register,
		// GET /v1/rewards, giỏ, checkout, bộ sưu tập
		rewards.NewHandler(s.shop, s.auth, s.features, logger).Register,
		// GET / PUT /v1/me/appearance
		appearance.NewHandler(s.looks, s.auth, s.features, logger).Register,
		// GET /v1/payments/products, POST / GET /v1/payments/orders, /v1/payments/subscription*
		payment.NewHandler(s.payments, s.auth, s.features, logger).Register,
		// Trang web /pay/{mã}
		payment.NewPayPage(s.payments, testCards, cfg.TrustedProxy, clock.RealClock{}, logger).Register,
		// GET / POST /v1/me/inapp-messages*, message-preferences
		campaign.NewHandler(s.campaigns, s.auth, s.features, logger).Register,
		push.NewHandler(s.pushTokens, s.auth, logger).Register,
	}
	// Local: process này tự trả ảnh ở /images. Trên VPS việc đó của Caddy.
	if cfg.ImageDir != "" && cfg.ServeImages {
		routes = append(routes, func(mux *http.ServeMux) { images.Register(mux, cfg.ImageDir) })
	}
	return routes
}
