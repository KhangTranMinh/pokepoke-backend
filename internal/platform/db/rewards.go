package db

// Kho quà (docs/api.md §18). Luật nghiệp vụ ở internal/feature/explore/rewards. Kho chỉ được đổi bằng cách cộng / bớt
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

// CartItem is a reward in a cart.
type CartItem struct {
	UserReward
	AddedAt int64 // epoch millis
}

// CollectionItem is a redeemed reward.
type CollectionItem struct {
	Reward
	RedeemedAt int64 // epoch millis
}

// OrderLine is one card of a checkout.
type OrderLine struct {
	RewardID, Price int64
}

// CartItems returns the cart of userID, last added first, switched off and
// sold out rewards included.
func (d *DB) CartItems(ctx context.Context, userID string) ([]CartItem, error) {
	rows, err := d.ReadQ.ListCartItems(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list cart items: %w", err)
	}
	out := make([]CartItem, len(rows))
	for i, r := range rows {
		out[i] = CartItem{UserReward: UserReward{Reward: rewardOf(r.Reward), Owned: r.Owned, InCart: true}, AddedAt: r.AddedAt}
	}
	return out, nil
}

// Collection returns what userID has redeemed, newest first.
func (d *DB) Collection(ctx context.Context, userID string) ([]CollectionItem, error) {
	rows, err := d.ReadQ.ListCollection(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list collection: %w", err)
	}
	out := make([]CollectionItem, len(rows))
	for i, r := range rows {
		out[i] = CollectionItem{Reward: rewardOf(r.Reward), RedeemedAt: r.RedeemedAt}
	}
	return out, nil
}

// DeleteCartItem removes a reward from the cart; nothing happens when it is
// not in it.
func (d *DB) DeleteCartItem(ctx context.Context, userID string, rewardID int64) error {
	if err := d.WriteQ.DeleteCartItem(ctx, sqlc.DeleteCartItemParams{UserID: userID, RewardID: rewardID}); err != nil {
		return fmt.Errorf("delete cart item: %w", err)
	}
	return nil
}

// RewardForUserTx reads one reward as userID sees it; false when there is none.
func RewardForUserTx(ctx context.Context, tx *sql.Tx, userID string, id int64) (UserReward, bool, error) {
	r, err := sqlc.New(tx).GetRewardForUser(ctx, sqlc.GetRewardForUserParams{UserID: userID, ID: id})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return UserReward{}, false, nil
	case err != nil:
		return UserReward{}, false, fmt.Errorf("get reward of user: %w", err)
	}
	return UserReward{Reward: rewardOf(r.Reward), Owned: r.Owned, InCart: r.InCart}, true, nil
}

// CountCartItemsTx counts the rewards in the cart of userID.
func CountCartItemsTx(ctx context.Context, tx *sql.Tx, userID string) (int64, error) {
	n, err := sqlc.New(tx).CountCartItems(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("count cart items: %w", err)
	}
	return n, nil
}

// InsertCartItemTx adds a reward to the cart; one already there keeps its time.
func InsertCartItemTx(ctx context.Context, tx *sql.Tx, userID string, rewardID, nowMillis int64) error {
	if err := sqlc.New(tx).InsertCartItem(ctx, sqlc.InsertCartItemParams{UserID: userID, RewardID: rewardID, AddedAt: nowMillis}); err != nil {
		return fmt.Errorf("insert cart item: %w", err)
	}
	return nil
}

// DeleteCartItemTx is DeleteCartItem inside tx.
func DeleteCartItemTx(ctx context.Context, tx *sql.Tx, userID string, rewardID int64) error {
	if err := sqlc.New(tx).DeleteCartItem(ctx, sqlc.DeleteCartItemParams{UserID: userID, RewardID: rewardID}); err != nil {
		return fmt.Errorf("delete cart item: %w", err)
	}
	return nil
}

// TakeRewardStockTx takes one card out of the stock. false when the reward is
// sold out or switched off; nothing changed then.
func TakeRewardStockTx(ctx context.Context, tx *sql.Tx, id, nowMillis int64) (bool, error) {
	n, err := sqlc.New(tx).TakeRewardStock(ctx, sqlc.TakeRewardStockParams{UpdatedAt: nowMillis, ID: id})
	if err != nil {
		return false, fmt.Errorf("take reward stock: %w", err)
	}
	return n == 1, nil
}

// RewardOrderByCheckoutTx finds the order userID made with checkoutID, its
// lines by reward id; false when there is none.
func RewardOrderByCheckoutTx(ctx context.Context, tx *sql.Tx, userID, checkoutID string) (id, total int64, lines []OrderLine, ok bool, err error) {
	q := sqlc.New(tx)
	o, err := q.GetRewardOrderByCheckout(ctx, sqlc.GetRewardOrderByCheckoutParams{UserID: userID, CheckoutID: checkoutID})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, 0, nil, false, nil
	case err != nil:
		return 0, 0, nil, false, fmt.Errorf("get reward order: %w", err)
	}
	rows, err := q.ListRewardOrderPrices(ctx, o.ID)
	if err != nil {
		return 0, 0, nil, false, fmt.Errorf("list reward order items: %w", err)
	}
	lines = make([]OrderLine, len(rows))
	for i, r := range rows {
		lines[i] = OrderLine{RewardID: r.RewardID, Price: r.Price}
	}
	return o.ID, o.Total, lines, true, nil
}

// InsertRewardOrderTx stores an order with its lines and returns its id. A
// second order of the same checkout id, or a card the user already has, is
// refused by the database.
func InsertRewardOrderTx(ctx context.Context, tx *sql.Tx, userID, checkoutID string, total, balanceAfter, nowMillis int64, lines []OrderLine) (int64, error) {
	q := sqlc.New(tx)
	id, err := q.InsertRewardOrder(ctx, sqlc.InsertRewardOrderParams{
		UserID: userID, CheckoutID: checkoutID, Total: total, BalanceAfter: balanceAfter, CreatedAt: nowMillis,
	})
	if err != nil {
		return 0, fmt.Errorf("insert reward order: %w", err)
	}
	for _, l := range lines {
		if err := q.InsertRewardOrderItem(ctx, sqlc.InsertRewardOrderItemParams{OrderID: id, UserID: userID, RewardID: l.RewardID, Price: l.Price}); err != nil {
			return 0, fmt.Errorf("insert reward order item: %w", err)
		}
	}
	return id, nil
}
