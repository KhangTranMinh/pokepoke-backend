package rewards

// Việc của người vận hành (trang /admin/operations/rewards): tìm thẻ, tạo quà, sửa, bật / tắt, cộng / bớt kho, xem đơn.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Found is a card of a search. RewardID is set when it already is a reward.
type Found struct {
	tcgdex.CardSummary
	RewardID int64
}

// Draft is a card about to become a reward, with what is suggested for it.
type Draft struct {
	Card     tcgdex.Card
	Rarity   string
	Price    int64
	RewardID int64 // set when the card already is a reward
}

// Search finds cards with an image by name; page counts from 1. more reports
// whether a next page may have cards.
func (s *Service) Search(ctx context.Context, name string, page int) (found []Found, more bool, err error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxSearch || page < 1 {
		return nil, false, ErrInvalid
	}
	cards, err := s.cards.Search(ctx, name, page, SearchPage)
	if err != nil {
		return nil, false, err
	}
	have, err := s.store.RewardCards(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, c := range cards {
		found = append(found, Found{CardSummary: c, RewardID: have[c.ID]})
	}
	return found, len(cards) == SearchPage, nil
}

// Draft reads a card from TCGdex for the add form.
func (s *Service) Draft(ctx context.Context, cardID string) (Draft, error) {
	card, err := s.cards.Card(ctx, cardID)
	if err != nil {
		return Draft{}, err
	}
	if !tcgdex.ValidImage(card.Image) {
		return Draft{}, tcgdex.ErrNoImage
	}
	have, err := s.store.RewardCards(ctx)
	if err != nil {
		return Draft{}, err
	}
	rarity := RarityOf(card.Rarity)
	return Draft{Card: card, Rarity: rarity, Price: suggestedPrices[rarity], RewardID: have[card.ID]}, nil
}

// Details are what the operator decides about a reward and can change later.
type Details struct {
	Name, Rarity string
	Price        int64
}

// Valid reports whether d can be stored.
func (d Details) Valid() bool {
	return d.Name != "" && d.Name == strings.TrimSpace(d.Name) && utf8.RuneCountInString(d.Name) <= MaxName &&
		slices.Contains(Rarities, d.Rarity) && d.Price >= 1 && d.Price <= MaxPrice
}

// Create makes a reward, switched off, from a TCGdex card and returns its id.
// The image is downloaded and checked before anything is stored.
func (s *Service) Create(ctx context.Context, cardID string, d Details, stock int64) (int64, error) {
	if s.files == nil {
		return 0, ErrNoImages
	}
	if !d.Valid() || stock < 0 || stock > MaxStock {
		return 0, ErrInvalid
	}
	have, err := s.store.RewardCards(ctx)
	if err != nil {
		return 0, fmt.Errorf("create reward: %w", err)
	}
	if have[cardID] != 0 {
		return 0, ErrExists
	}
	card, err := s.cards.Card(ctx, cardID)
	if err != nil {
		return 0, fmt.Errorf("create reward: %w", err)
	}
	data, err := s.cards.Image(ctx, card.Image)
	if err != nil {
		return 0, fmt.Errorf("create reward: %w", err)
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, fmt.Errorf("create reward: %w", err)
	}
	file := hex.EncodeToString(b[:]) + ".png"
	if err := s.files.SaveCard(file, data); err != nil {
		return 0, fmt.Errorf("create reward: %w", err)
	}
	id, err := s.store.InsertReward(ctx, db.Reward{
		CardID: cardID, CardSet: card.Set.Name, CardImage: card.Image, ImageFile: file,
		Name: d.Name, Rarity: d.Rarity, Price: d.Price, Stock: stock, CreatedAt: s.clk.Now().UnixMilli(),
	})
	if err != nil {
		if rmErr := s.files.RemoveCard(file); rmErr != nil {
			s.log.WarnContext(ctx, "image of a failed reward left behind", "error", rmErr)
		}
		// Made by someone else since the check above.
		if have, lookErr := s.store.RewardCards(ctx); lookErr == nil && have[cardID] != 0 {
			return 0, ErrExists
		}
		return 0, fmt.Errorf("create reward: %w", err)
	}
	return id, nil
}

// Reward reads one reward; ErrNotFound.
func (s *Service) Reward(ctx context.Context, id int64) (db.RewardStats, error) {
	r, ok, err := s.store.Reward(ctx, id)
	if err != nil {
		return db.RewardStats{}, err
	}
	if !ok {
		return db.RewardStats{}, ErrNotFound
	}
	return r, nil
}

// Rewards returns up to limit rewards, newest first, older than beforeID (0 =
// from the newest).
func (s *Service) Rewards(ctx context.Context, beforeID int64, limit int) ([]db.RewardStats, error) {
	return s.store.Rewards(ctx, beforeID, limit)
}

// Orders returns up to limit orders, newest first, older than beforeID.
func (s *Service) Orders(ctx context.Context, beforeID int64, limit int) ([]db.RewardOrder, error) {
	return s.store.RewardOrders(ctx, beforeID, limit)
}

// Update changes the name, rarity and price of a reward.
func (s *Service) Update(ctx context.Context, id int64, d Details) error {
	if !d.Valid() {
		return ErrInvalid
	}
	ok, err := s.store.UpdateReward(ctx, id, d.Name, d.Rarity, d.Price, s.clk.Now().UnixMilli())
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// SetEnabled switches a reward on or off.
func (s *Service) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	ok, err := s.store.SetRewardEnabled(ctx, id, enabled, s.clk.Now().UnixMilli())
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// AddStock adds delta to the stock (negative takes away) and returns the new
// stock. ErrStock changes nothing.
func (s *Service) AddStock(ctx context.Context, id, delta int64) (int64, error) {
	if delta == 0 || delta > MaxStockChange || delta < -MaxStockChange {
		return 0, ErrInvalid
	}
	stock, ok, err := s.store.AddRewardStock(ctx, id, delta, MaxStock, s.clk.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	if !ok {
		if _, err := s.Reward(ctx, id); errors.Is(err, ErrNotFound) {
			return 0, ErrNotFound
		}
		return 0, ErrStock
	}
	return stock, nil
}
