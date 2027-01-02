package chatbot

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// IntentCounts counts the answers of the last 24 hours and 7 days by intent,
// for the Chatbot page of /admin.
func (s *Service) IntentCounts(ctx context.Context) ([]db.ChatbotIntentCount, error) {
	now := s.clk.Now()
	return s.store.ChatbotIntentCounts(ctx, now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
}
