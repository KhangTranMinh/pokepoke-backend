package rewards

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Item is a Reward of api.md §18.
type Item struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Rarity     string `json:"rarity"`
	ImageURL   string `json:"imageUrl"`
	Price      int64  `json:"price"`
	FinalPrice int64  `json:"finalPrice"`
	Stock      int64  `json:"stock"`
	Available  bool   `json:"available"`
	Owned      bool   `json:"owned"`
	InCart     bool   `json:"inCart"`
}

// List is the response of GET /v1/rewards.
type List struct {
	Items           []Item `json:"items"`
	DiscountPercent int    `json:"discountPercent"`
	CreditBalance   int64  `json:"creditBalance"`
}

// FinalPrice is price after a discount of percent, rounded down (api.md §18.2).
func FinalPrice(price int64, percent int) int64 { return price * int64(100-percent) / 100 }

// ImageURL is where the image of r is served: the placeholder while the file is
// not there (after a database restore, until the job has downloaded it).
func (s *Service) ImageURL(r db.Reward) string {
	if s.files == nil || !s.files.HasCard(r.ImageFile) {
		return s.imageBaseURL + "/placeholder.png"
	}
	return s.imageBaseURL + "/cards/" + r.ImageFile
}

// Item is r as a user with a discount of percent sees it.
func (s *Service) Item(r db.UserReward, percent int) Item {
	return Item{
		ID: r.ID, Name: r.Name, Rarity: r.Rarity, ImageURL: s.ImageURL(r.Reward), Price: r.Price, FinalPrice: FinalPrice(r.Price, percent),
		Stock: r.Stock, Available: r.Enabled, Owned: r.Owned, InCart: r.InCart,
	}
}

// List is the shop of userID: every reward that is switched on, sold out ones
// included, newest first.
func (s *Service) List(ctx context.Context, userID string) (List, error) {
	account, err := s.credits.Balance(ctx, userID)
	if err != nil {
		return List{}, err
	}
	percent, err := s.discount(ctx, userID)
	if err != nil {
		return List{}, err
	}
	rows, err := s.store.RewardsForUser(ctx, userID)
	if err != nil {
		return List{}, err
	}
	out := List{Items: []Item{}, DiscountPercent: percent, CreditBalance: account.Balance}
	for _, r := range rows {
		if r.Enabled {
			out.Items = append(out.Items, s.Item(r, percent))
		}
	}
	return out, nil
}
