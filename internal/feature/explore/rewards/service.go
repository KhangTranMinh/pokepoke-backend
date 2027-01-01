// Package rewards is the card shop (docs/api.md §18): the rewards the operator
// makes from TCGdex cards, their images, the list the apps show, the cart,
// the checkout and the collection.
package rewards

// Ba điều giữ cho kho quà đúng:
//   - Kho chỉ cộng / bớt (AddStock), không bao giờ ghi một con số đè lên, và không xuống dưới 0.
//   - Quà không bị xóa, chỉ tắt: quà đã đổi vẫn còn trong bộ sưu tập.
//   - Ảnh tải xong và kiểm xong mới ghi vào DB; ghi DB lỗi thì xóa file. TCGdex lỗi thì không có gì được tạo.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Limits of what the operator types.
const (
	MaxName        = 80
	MaxPrice       = 100_000
	MaxStock       = 100_000
	MaxStockChange = 10_000
	maxSearch      = 50
	// SearchPage is the number of cards of one search page.
	SearchPage = 24
)

var (
	// ErrNotFound means there is no such reward.
	ErrNotFound = errors.New("rewards: not found")
	// ErrNoImages means the image cache is off (IMAGE_DIR not set).
	ErrNoImages = errors.New("rewards: image cache is off")
	// ErrExists means the card already is a reward.
	ErrExists = errors.New("rewards: card is already a reward")
	// ErrInvalid means a name, rarity, price, stock or amount is out of bounds.
	ErrInvalid = errors.New("rewards: invalid value")
	// ErrStock means the change would take the stock out of 0..MaxStock.
	ErrStock = errors.New("rewards: stock would be out of range")
)

// Cards is TCGdex (implemented by *tcgdex.Client).
type Cards interface {
	Search(ctx context.Context, name string, page, pageSize int) ([]tcgdex.CardSummary, error)
	Card(ctx context.Context, id string) (tcgdex.Card, error)
	Image(ctx context.Context, base string) ([]byte, error)
}

// Files are the card images (implemented by images.Store).
type Files interface {
	SaveCard(name string, data []byte) error
	HasCard(name string) bool
	RemoveCard(name string) error
}

// Credits is the ledger (implemented by *credit.Service).
type Credits interface {
	Balance(ctx context.Context, userID string) (db.CreditAccount, error)
	EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error)
	Apply(ctx context.Context, tx *sql.Tx, c credit.Change) (credit.Result, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// Entitlements says what the user's plan takes off a price (implemented by
// *payment.Service).
type Entitlements interface {
	// RewardDiscountPercent is 0..100; for showing prices.
	RewardDiscountPercent(ctx context.Context, userID string) (int, error)
	// RewardDiscountPercentTx is the discount of what is paid or recorded in tx.
	RewardDiscountPercentTx(ctx context.Context, tx *sql.Tx, userID string) (int, error)
}

// NoEntitlements gives no discount.
type NoEntitlements struct{}

// RewardDiscountPercent returns 0.
func (NoEntitlements) RewardDiscountPercent(context.Context, string) (int, error) { return 0, nil }

// RewardDiscountPercentTx returns 0.
func (NoEntitlements) RewardDiscountPercentTx(context.Context, *sql.Tx, string) (int, error) {
	return 0, nil
}

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	CartItems(ctx context.Context, userID string) ([]db.CartItem, error)
	DeleteCartItem(ctx context.Context, userID string, rewardID int64) error
	Collection(ctx context.Context, userID string) ([]db.CollectionItem, error)
	RewardsForUser(ctx context.Context, userID string) ([]db.UserReward, error)
	Reward(ctx context.Context, id int64) (db.RewardStats, bool, error)
	Rewards(ctx context.Context, beforeID int64, limit int) ([]db.RewardStats, error)
	RewardCards(ctx context.Context) (map[string]int64, error)
	RewardImages(ctx context.Context) ([]db.Reward, error)
	InsertReward(ctx context.Context, r db.Reward) (int64, error)
	UpdateReward(ctx context.Context, id int64, name, rarity string, price, nowMillis int64) (bool, error)
	SetRewardEnabled(ctx context.Context, id int64, enabled bool, nowMillis int64) (bool, error)
	AddRewardStock(ctx context.Context, id, delta, maxStock, nowMillis int64) (int64, bool, error)
	RewardOrders(ctx context.Context, beforeID int64, limit int) ([]db.RewardOrder, error)
}

// Service implements the shop.
type Service struct {
	store        Store
	credits      Credits
	recorder     Recorder
	plans        Entitlements
	cards        Cards
	files        Files // nil when the image cache is off: no reward can be made
	imageBaseURL string
	clk          clock.Clock
	log          *slog.Logger
}

// NewService builds the service; imageBaseURL is PUBLIC_IMAGE_BASE_URL.
func NewService(store Store, credits Credits, recorder Recorder, plans Entitlements, cards Cards, files Files, imageBaseURL string, clk clock.Clock, log *slog.Logger) *Service {
	return &Service{
		store: store, credits: credits, recorder: recorder, plans: plans, cards: cards, files: files,
		imageBaseURL: strings.TrimRight(imageBaseURL, "/"), clk: clk, log: log,
	}
}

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

// Ready reports whether rewards can be made (IMAGE_DIR is set).
func (s *Service) Ready() bool { return s.files != nil }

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
