package rewards

// Đổi quà (api.md §18.3). Giữ cho đúng:
//   - Đổi quà là MỘT transaction: trừ kho có điều kiện -> credit -> đơn -> bỏ khỏi giỏ -> sự kiện. Lỗi ở đâu
//     cũng rollback hết.
//   - Gửi lại cùng checkoutId sau khi thành công -> đơn cũ, không đụng gì nữa.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const orderKey = "order:%d" // credit idempotency key (design.md §13.3)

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
