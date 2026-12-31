package rewards

// Giỏ, đổi quà và bộ sưu tập (api.md §18.2–§18.4). Giữ cho đúng:
//   - Giỏ không giữ chỗ: giá, kho, trạng thái luôn đọc mới.
//   - Đổi quà là MỘT transaction: trừ kho có điều kiện -> credit -> đơn -> bỏ khỏi giỏ -> sự kiện. Lỗi ở đâu
//     cũng rollback hết.
//   - Gửi lại cùng checkoutId sau khi thành công -> đơn cũ, không đụng gì nữa.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Limits of the cart and of one checkout (api.md §18).
const (
	MaxCartItems     = 20
	MaxCheckoutItems = 20
)

const orderKey = "order:%d" // credit idempotency key (design.md §13.3)

var (
	// ErrOwned means the user already has the card.
	ErrOwned = errors.New("rewards: already owned")
	// ErrCartFull means the cart holds MaxCartItems rewards.
	ErrCartFull = errors.New("rewards: cart is full")
)

// Reasons a checkout is refused, in the order of api.md §18.3: when several
// apply, the first one is answered.
const (
	ReasonOutOfStock   = "reward_out_of_stock"
	ReasonUnavailable  = "reward_unavailable"
	ReasonOwned        = "reward_owned"
	ReasonPriceChanged = "price_changed"
)

// RefusedError is a checkout refused because of some of its rewards. Nothing
// was written. Not enough credit is *credit.InsufficientError instead.
type RefusedError struct {
	Reason    string  // Reason*
	RewardIDs []int64 // every reward of the request with that reason, in request order
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("rewards: checkout refused: %s %v", e.Reason, e.RewardIDs)
}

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

// Line is one reward of a checkout with the price the user saw, or paid.
type Line struct {
	RewardID   int64 `json:"rewardId"`
	FinalPrice int64 `json:"finalPrice"`
}

// Order is the response of POST /v1/me/checkout.
type Order struct {
	OrderID         int64  `json:"orderId"`
	Items           []Line `json:"items"`
	TotalFinalPrice int64  `json:"totalFinalPrice"`
	CreditBalance   int64  `json:"creditBalance"`
}

// Redeemed is one card of the collection.
type Redeemed struct {
	Reward     Item   `json:"reward"`
	RedeemedAt string `json:"redeemedAt"`
}

// Collection is the response of GET /v1/me/rewards.
type Collection struct {
	Items []Redeemed `json:"items"`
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

// Checkout redeems every line or none. checkoutID identifies one press: after a
// success, the same id returns that order (whatever lines are sent with it),
// with the balance of now. lines are 1..MaxCheckoutItems different rewards, as
// the handler checked.
//
// Errors: *RefusedError, *credit.InsufficientError, credit.ErrUnknownUser.
func (s *Service) Checkout(ctx context.Context, userID, checkoutID string, lines []Line) (Order, error) {
	now := s.clk.Now().UnixMilli()
	var out Order
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		// Opens the account (with its gift) and refuses a deleted user.
		account, err := s.credits.EnsureAccount(ctx, tx, userID)
		if err != nil {
			return err
		}
		id, total, paid, done, err := db.RewardOrderByCheckoutTx(ctx, tx, userID, checkoutID)
		if err != nil {
			return err
		}
		if done {
			out = order(id, total, account.Balance, paid)
			return nil
		}
		// The plan of this moment prices the order: a price the user saw with
		// another one is price_changed.
		percent, err := s.discountTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		bought, total, err := check(ctx, tx, userID, percent, lines)
		if err != nil {
			return err
		}
		for _, l := range bought {
			taken, err := db.TakeRewardStockTx(ctx, tx, l.RewardID, now)
			if err != nil {
				return err
			}
			if !taken { // check saw stock in this transaction; the statement has the last word
				return &RefusedError{Reason: ReasonOutOfStock, RewardIDs: []int64{l.RewardID}}
			}
		}
		if account.Balance < total {
			return &credit.InsufficientError{Balance: account.Balance, Required: total}
		}
		id, err = db.InsertRewardOrderTx(ctx, tx, userID, checkoutID, total, account.Balance-total, now, bought)
		if err != nil {
			return err
		}
		if total > 0 { // the ledger has no entry of 0
			if _, err := s.credits.Apply(ctx, tx, credit.Change{
				UserID: userID, Amount: -total, Reason: credit.ReasonRewardRedeem, Key: fmt.Sprintf(orderKey, id),
			}); err != nil {
				return fmt.Errorf("pay order: %w", err)
			}
		}
		for _, l := range bought {
			if err := db.DeleteCartItemTx(ctx, tx, userID, l.RewardID); err != nil {
				return err
			}
			if err := s.record(ctx, tx, events.RewardRedeemed, userID, l.RewardID, l.Price); err != nil {
				return err
			}
		}
		out = order(id, total, account.Balance-total, bought)
		return nil
	})
	if err != nil {
		return Order{}, fmt.Errorf("checkout: %w", err)
	}
	return out, nil
}

// check compares the lines with the rewards as they are now and returns them
// as order lines with their total, or the first refusal of api.md §18.3 with
// every reward it applies to.
func check(ctx context.Context, tx *sql.Tx, userID string, percent int, lines []Line) ([]db.OrderLine, int64, error) {
	refused := map[string][]int64{}
	bought := make([]db.OrderLine, 0, len(lines))
	var total int64
	for _, l := range lines {
		r, ok, err := db.RewardForUserTx(ctx, tx, userID, l.RewardID)
		if err != nil {
			return nil, 0, err
		}
		refuse := func(reason string) { refused[reason] = append(refused[reason], l.RewardID) }
		if !ok { // an id that never existed cannot be redeemed either
			refuse(ReasonUnavailable)
			continue
		}
		price := FinalPrice(r.Price, percent)
		if r.Stock <= 0 {
			refuse(ReasonOutOfStock)
		}
		if !r.Enabled {
			refuse(ReasonUnavailable)
		}
		if r.Owned {
			refuse(ReasonOwned)
		}
		if price != l.FinalPrice {
			refuse(ReasonPriceChanged)
		}
		bought = append(bought, db.OrderLine{RewardID: l.RewardID, Price: price})
		total += price
	}
	for _, reason := range []string{ReasonOutOfStock, ReasonUnavailable, ReasonOwned, ReasonPriceChanged} {
		if ids := refused[reason]; len(ids) > 0 {
			return nil, 0, &RefusedError{Reason: reason, RewardIDs: ids}
		}
	}
	return bought, total, nil
}

// order is the response of an order; its lines are by reward id, so a repeated
// checkout answers the same as the first one.
func order(id, total, balance int64, lines []db.OrderLine) Order {
	out := Order{OrderID: id, TotalFinalPrice: total, CreditBalance: balance, Items: make([]Line, len(lines))}
	for i, l := range lines {
		out.Items[i] = Line{RewardID: l.RewardID, FinalPrice: l.Price}
	}
	slices.SortFunc(out.Items, func(a, b Line) int { return int(a.RewardID - b.RewardID) })
	return out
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
			Reward: s.Item(db.UserReward{Reward: r.Reward, Owned: true}, percent), RedeemedAt: isoTime(r.RedeemedAt),
		})
	}
	return out, nil
}
