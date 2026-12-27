package payment

// Quyền lợi mà server tự áp dụng: lượt thử lại của quiz và giảm giá kho quà. quiz, rewards và appearance khai
// interface của riêng chúng; *Service này cài đặt, nên chỉ cần nối ở cmd/server.
//
// Mỗi quyền lợi có hai bản: bản thường để hiển thị (đọc qua pool đọc) và bản ...Tx để QUYẾT ĐỊNH trong
// transaction của nơi gọi (giá lúc đổi quà, số lượt lúc trả lời đầu). DB chỉ có một kết nối ghi, nên đọc gói
// trong transaction là thấy đúng gói tại lúc ghi; gọi bản thường ở đó cũng được nhưng không chắc còn đúng.

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func planAt(sub db.Subscription, found bool, now time.Time) string {
	if !found || statusAt(sub, now) == SubscriptionExpired {
		return ""
	}
	return sub.PlanID
}

// CurrentPlan is the plan whose benefits userID has now, "" when they have
// none: active, canceled until the period ends, or past_due (grace).
func (s *Service) CurrentPlan(ctx context.Context, userID string) (string, error) {
	sub, found, err := s.store.Subscription(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("current plan: %w", err)
	}
	return planAt(sub, found, s.clk.Now()), nil
}

// CurrentPlanTx is CurrentPlan as of tx.
func (s *Service) CurrentPlanTx(ctx context.Context, tx *sql.Tx, userID string) (string, error) {
	sub, found, err := db.SubscriptionTx(ctx, tx, userID)
	if err != nil {
		return "", fmt.Errorf("current plan: %w", err)
	}
	return planAt(sub, found, s.clk.Now()), nil
}

// QuizRetries is the extra choices of a quiz the user would start now.
func (s *Service) QuizRetries(ctx context.Context, userID string) (int, error) {
	plan, err := s.CurrentPlan(ctx, userID)
	return PlanEntitlements(plan).QuizRetries, err
}

// QuizRetriesTx is QuizRetries as of tx.
func (s *Service) QuizRetriesTx(ctx context.Context, tx *sql.Tx, userID string) (int, error) {
	plan, err := s.CurrentPlanTx(ctx, tx, userID)
	return PlanEntitlements(plan).QuizRetries, err
}

// RewardDiscountPercent is what the plan takes off a reward price.
func (s *Service) RewardDiscountPercent(ctx context.Context, userID string) (int, error) {
	plan, err := s.CurrentPlan(ctx, userID)
	return PlanEntitlements(plan).RewardDiscountPercent, err
}

// RewardDiscountPercentTx is RewardDiscountPercent as of tx.
func (s *Service) RewardDiscountPercentTx(ctx context.Context, tx *sql.Tx, userID string) (int, error) {
	plan, err := s.CurrentPlanTx(ctx, tx, userID)
	return PlanEntitlements(plan).RewardDiscountPercent, err
}
