package rewards

// Bộ sưu tập: thẻ user đã đổi (api.md §18.4).

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// Redeemed is one card of the collection.
type Redeemed struct {
	Reward     Item   `json:"reward"`
	RedeemedAt string `json:"redeemedAt"`
}

// Collection is the response of GET /v1/me/rewards.
type Collection struct {
	Items []Redeemed `json:"items"`
}

// Collection is what userID has redeemed, newest first, switched off rewards
// included.
func (s *Service) Collection(ctx context.Context, userID string) (Collection, error) {
	percent, err := s.discount(ctx, userID)
	if err != nil {
		return Collection{}, err
	}
	rows, err := s.store.Collection(ctx, userID)
	if err != nil {
		return Collection{}, err
	}
	out := Collection{Items: []Redeemed{}}
	for _, r := range rows {
		out.Items = append(out.Items, Redeemed{
			Reward: s.Item(db.UserReward{Reward: r.Reward, Owned: true}, percent), RedeemedAt: text.ISOMillis(r.RedeemedAt),
		})
	}
	return out, nil
}
