package db

// Kho quà (docs/api.md §18). Luật nghiệp vụ ở internal/feature/rewards. Kho chỉ được đổi bằng cách cộng / bớt
// trong một câu UPDATE có điều kiện, nên không bao giờ âm và không ghi đè lên lần trừ của người đang đổi.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Reward is one card of the shop.
type Reward struct {
	ID        int64
	CardID    string // TCGdex card id
	CardSet   string
	CardImage string // TCGdex image URL without quality and extension
	ImageFile string // file name in IMAGE_DIR/cards/
	Name      string
	Rarity    string
	Price     int64
	Stock     int64
	Enabled   bool
	CreatedAt int64 // epoch millis
	UpdatedAt int64 // epoch millis
}

// UserReward is a reward as one user sees it.
type UserReward struct {
	Reward
	Owned, InCart bool
}

// RewardStats is a reward with how often it was redeemed, for the operator.
type RewardStats struct {
	Reward
	Redeemed int64
}

// RewardOrder is one checkout, for the operator.
type RewardOrder struct {
	ID        int64
	Email     string
	Total     int64
	CreatedAt int64
	Items     []RewardOrderItem
}

// RewardOrderItem is one card of an order.
type RewardOrderItem struct {
	RewardID int64
	Name     string
	Price    int64
}

func rewardOf(r sqlc.Reward) Reward {
	return Reward{
		ID: r.ID, CardID: r.CardID, CardSet: r.CardSet, CardImage: r.CardImage, ImageFile: r.ImageFile, Name: r.Name,
		Rarity: r.Rarity, Price: r.Price, Stock: r.Stock, Enabled: r.Enabled != 0, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// RewardsForUser returns every reward, switched off ones included, newest
// first, each with what userID has of it.
func (d *DB) RewardsForUser(ctx context.Context, userID string) ([]UserReward, error) {
	rows, err := d.ReadQ.ListRewardsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list rewards of user: %w", err)
	}
	out := make([]UserReward, len(rows))
	for i, r := range rows {
		out[i] = UserReward{Reward: rewardOf(r.Reward), Owned: r.Owned, InCart: r.InCart}
	}
	return out, nil
}

// Reward reads one reward; false when there is none.
func (d *DB) Reward(ctx context.Context, id int64) (RewardStats, bool, error) {
	r, err := d.ReadQ.GetReward(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return RewardStats{}, false, nil
	case err != nil:
		return RewardStats{}, false, fmt.Errorf("get reward: %w", err)
	}
	return RewardStats{Reward: rewardOf(r.Reward), Redeemed: r.Redeemed}, true, nil
}

// Rewards returns up to limit rewards, newest first, older than the reward
// beforeID (0 = from the newest).
func (d *DB) Rewards(ctx context.Context, beforeID int64, limit int) ([]RewardStats, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := d.ReadQ.ListRewards(ctx, sqlc.ListRewardsParams{BeforeID: beforeID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list rewards: %w", err)
	}
	out := make([]RewardStats, len(rows))
	for i, r := range rows {
		out[i] = RewardStats{Reward: rewardOf(r.Reward), Redeemed: r.Redeemed}
	}
	return out, nil
}

// RewardCards maps the TCGdex card id of every reward to the reward.
func (d *DB) RewardCards(ctx context.Context) (map[string]int64, error) {
	rows, err := d.ReadQ.ListRewardCards(ctx)
	if err != nil {
		return nil, fmt.Errorf("list reward cards: %w", err)
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.CardID] = r.ID
	}
	return out, nil
}

// RewardImages lists id, image source and file of every reward; the other
// fields are empty.
func (d *DB) RewardImages(ctx context.Context) ([]Reward, error) {
	rows, err := d.ReadQ.ListRewardImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("list reward images: %w", err)
	}
	out := make([]Reward, len(rows))
	for i, r := range rows {
		out[i] = Reward{ID: r.ID, CardImage: r.CardImage, ImageFile: r.ImageFile}
	}
	return out, nil
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// InsertReward stores r and returns its id. A second reward of the same card
// is a unique violation.
func (d *DB) InsertReward(ctx context.Context, r Reward) (int64, error) {
	id, err := d.WriteQ.InsertReward(ctx, sqlc.InsertRewardParams{
		CardID: r.CardID, CardSet: r.CardSet, CardImage: r.CardImage, ImageFile: r.ImageFile, Name: r.Name, Rarity: r.Rarity,
		Price: r.Price, Stock: r.Stock, Enabled: flag(r.Enabled), CreatedAt: r.CreatedAt, UpdatedAt: r.CreatedAt,
	})
	if err != nil {
		return 0, fmt.Errorf("insert reward: %w", err)
	}
	return id, nil
}

// UpdateReward changes what a reward is called, its rarity and its price;
// false when there is no such reward.
func (d *DB) UpdateReward(ctx context.Context, id int64, name, rarity string, price, nowMillis int64) (bool, error) {
	n, err := d.WriteQ.UpdateReward(ctx, sqlc.UpdateRewardParams{Name: name, Rarity: rarity, Price: price, UpdatedAt: nowMillis, ID: id})
	if err != nil {
		return false, fmt.Errorf("update reward: %w", err)
	}
	return n > 0, nil
}

// SetRewardEnabled switches a reward; false when there is none.
func (d *DB) SetRewardEnabled(ctx context.Context, id int64, enabled bool, nowMillis int64) (bool, error) {
	n, err := d.WriteQ.SetRewardEnabled(ctx, sqlc.SetRewardEnabledParams{Enabled: flag(enabled), UpdatedAt: nowMillis, ID: id})
	if err != nil {
		return false, fmt.Errorf("switch reward: %w", err)
	}
	return n > 0, nil
}

// AddRewardStock adds delta (negative takes away) to the stock in one
// statement. false when there is no such reward or the result would not be in
// 0..maxStock; nothing changed then.
func (d *DB) AddRewardStock(ctx context.Context, id, delta, maxStock, nowMillis int64) (stock int64, ok bool, err error) {
	stock, err = d.WriteQ.AddRewardStock(ctx, sqlc.AddRewardStockParams{Delta: delta, UpdatedAt: nowMillis, ID: id, MaxStock: maxStock})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("add reward stock: %w", err)
	}
	return stock, true, nil
}

// RewardOrders returns up to limit orders, newest first, older than the order
// beforeID (0 = from the newest).
func (d *DB) RewardOrders(ctx context.Context, beforeID int64, limit int) ([]RewardOrder, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := d.ReadQ.ListRewardOrderLines(ctx, sqlc.ListRewardOrderLinesParams{BeforeID: beforeID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list reward orders: %w", err)
	}
	var out []RewardOrder
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].ID != r.OrderID {
			out = append(out, RewardOrder{ID: r.OrderID, Email: r.Email, Total: r.Total, CreatedAt: r.CreatedAt})
		}
		o := &out[len(out)-1]
		o.Items = append(o.Items, RewardOrderItem{RewardID: r.RewardID, Name: r.Name, Price: r.Price})
	}
	return out, nil
}
