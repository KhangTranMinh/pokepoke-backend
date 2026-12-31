package rewards

// Giỏ (api.md §18.2). Giỏ không giữ chỗ: giá, kho, trạng thái luôn đọc mới. Đổi quà: checkout.go.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Limits of the cart and of one checkout (api.md §18).
const (
	MaxCartItems     = 20
	MaxCheckoutItems = 20
)

var (
	// ErrOwned means the user already has the card.
	ErrOwned = errors.New("rewards: already owned")
	// ErrCartFull means the cart holds MaxCartItems rewards.
	ErrCartFull = errors.New("rewards: cart is full")
)

// CartEntry is one item of the cart.
type CartEntry struct {
	Reward  Item   `json:"reward"`
	AddedAt string `json:"addedAt"`
}

// Cart is the response of the cart endpoints.
type Cart struct {
	Items           []CartEntry `json:"items"`
	TotalPrice      int64       `json:"totalPrice"`
	TotalFinalPrice int64       `json:"totalFinalPrice"`
	DiscountPercent int         `json:"discountPercent"`
	CreditBalance   int64       `json:"creditBalance"`
}

func isoTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05Z") }

func (s *Service) discount(ctx context.Context, userID string) (int, error) {
	percent, err := s.plans.RewardDiscountPercent(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("discount: %w", err)
	}
	return percent, nil
}

func (s *Service) discountTx(ctx context.Context, tx *sql.Tx, userID string) (int, error) {
	percent, err := s.plans.RewardDiscountPercentTx(ctx, tx, userID)
	if err != nil {
		return 0, fmt.Errorf("discount: %w", err)
	}
	return percent, nil
}

// Cart is the cart of userID. The totals count only what could be redeemed
// now: switched on, in stock and not owned.
func (s *Service) Cart(ctx context.Context, userID string) (Cart, error) {
	account, err := s.credits.Balance(ctx, userID)
	if err != nil {
		return Cart{}, err
	}
	percent, err := s.discount(ctx, userID)
	if err != nil {
		return Cart{}, err
	}
	rows, err := s.store.CartItems(ctx, userID)
	if err != nil {
		return Cart{}, err
	}
	out := Cart{Items: []CartEntry{}, DiscountPercent: percent, CreditBalance: account.Balance}
	for _, r := range rows {
		item := s.Item(r.UserReward, percent)
		out.Items = append(out.Items, CartEntry{Reward: item, AddedAt: isoTime(r.AddedAt)})
		if item.Available && item.Stock > 0 && !item.Owned {
			out.TotalPrice += item.Price
			out.TotalFinalPrice += item.FinalPrice
		}
	}
	return out, nil
}

// AddToCart puts a reward in the cart and returns the cart. One already there
// stays as it is, whatever happened to the reward since. A sold out reward can
// be added (the cart reserves nothing); ErrNotFound for an unknown or switched
// off one.
func (s *Service) AddToCart(ctx context.Context, userID string, rewardID int64) (Cart, error) {
	now := s.clk.Now().UnixMilli()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		// Refuses a deleted user.
		if _, err := s.credits.EnsureAccount(ctx, tx, userID); err != nil {
			return err
		}
		r, ok, err := db.RewardForUserTx(ctx, tx, userID, rewardID)
		switch {
		case err != nil:
			return err
		case !ok:
			return ErrNotFound
		case r.InCart:
			return nil
		case !r.Enabled:
			return ErrNotFound
		case r.Owned:
			return ErrOwned
		}
		n, err := db.CountCartItemsTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		if n >= MaxCartItems {
			return ErrCartFull
		}
		if err := db.InsertCartItemTx(ctx, tx, userID, rewardID, now); err != nil {
			return err
		}
		percent, err := s.discountTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, events.CartAdded, userID, rewardID, FinalPrice(r.Price, percent))
	})
	if err != nil {
		return Cart{}, fmt.Errorf("add to cart: %w", err)
	}
	return s.Cart(ctx, userID)
}

// RemoveFromCart takes a reward out of the cart, if it is there, and returns
// the cart.
func (s *Service) RemoveFromCart(ctx context.Context, userID string, rewardID int64) (Cart, error) {
	if err := s.store.DeleteCartItem(ctx, userID, rewardID); err != nil {
		return Cart{}, err
	}
	return s.Cart(ctx, userID)
}

func (s *Service) record(ctx context.Context, tx *sql.Tx, name, userID string, rewardID, price int64) error {
	c := httpx.ClientFrom(ctx)
	return s.recorder.Record(ctx, tx, events.Event{
		Name: name, UserID: userID, InstallationID: c.InstallationID, SessionID: c.SessionID,
		Properties: map[string]any{"rewardId": rewardID, "price": price},
	})
}
