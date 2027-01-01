// Package appearance is the avatar, frame, theme and app icon of an account
// (docs/api.md §20).
package appearance

// Hai phần của câu trả lời:
//   - selected: lựa chọn đã lưu, không bao giờ bị xóa khi hết gói.
//   - effective: phần gói hiện tại còn cho dùng, tính lúc đọc. Nên hết gói thì về mặc định, mua lại thì có lại.
// Avatar Pokémon miễn phí cho mọi người.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// ErrPokemonNotFound means the avatar is not a Pokémon of the list.
var ErrPokemonNotFound = errors.New("appearance: pokemon not found")

// PlanRequiredError refuses choosing something the plan does not unlock.
type PlanRequiredError struct{ Plan string } // the smallest plan that allows the whole choice

func (e *PlanRequiredError) Error() string { return "appearance: needs the plan " + e.Plan }

// Plans says which plan a user has, "" for none (implemented by
// *payment.Service).
type Plans interface {
	CurrentPlan(ctx context.Context, userID string) (string, error)
	CurrentPlanTx(ctx context.Context, tx *sql.Tx, userID string) (string, error)
}

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	Appearance(ctx context.Context, userID string) (db.Appearance, error)
	FindPokemon(ctx context.Context, id int64) (db.PokemonRecord, bool, error)
	GetUser(ctx context.Context, id string) (db.User, bool, error)
}

// Service implements the appearance.
type Service struct {
	store        Store
	plans        Plans
	imageBaseURL string
	clk          clock.Clock
}

// NewService builds the service; imageBaseURL is PUBLIC_IMAGE_BASE_URL.
func NewService(store Store, plans Plans, imageBaseURL string, clk clock.Clock) *Service {
	return &Service{store: store, plans: plans, imageBaseURL: strings.TrimRight(imageBaseURL, "/"), clk: clk}
}

// Choice is selected or effective; null is the default.
type Choice struct {
	AvatarPokemonID *int64  `json:"avatarPokemonId"`
	FrameID         *string `json:"frameId"`
	ThemeID         *string `json:"themeId"`
	IconID          *string `json:"iconId"`
}

// View is the response of GET and PUT /v1/me/appearance.
type View struct {
	Selected       Choice  `json:"selected"`
	Effective      Choice  `json:"effective"`
	AvatarImageURL *string `json:"avatarImageUrl"`
	Options        Options `json:"options"`
}

func nilIfEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func choice(a db.Appearance) Choice {
	c := Choice{FrameID: nilIfEmpty(a.FrameID), ThemeID: nilIfEmpty(a.ThemeID), IconID: nilIfEmpty(a.IconID)}
	if a.AvatarPokemonID != 0 {
		c.AvatarPokemonID = &a.AvatarPokemonID
	}
	return c
}

// effective is a without what plan does not unlock.
func effective(a db.Appearance, plan string) db.Appearance {
	keep := func(options []Option, id string) string {
		if need, ok := requiredPlan(options, id); ok && rank(plan) >= rank(need) {
			return id
		}
		return ""
	}
	a.FrameID, a.ThemeID, a.IconID = keep(catalog.Frames, a.FrameID), keep(catalog.Themes, a.ThemeID), keep(catalog.Icons, a.IconID)
	return a
}

func (s *Service) view(ctx context.Context, a db.Appearance, plan string) (View, error) {
	v := View{Selected: choice(a), Effective: choice(effective(a, plan)), Options: catalog}
	if a.AvatarPokemonID != 0 {
		p, ok, err := s.store.FindPokemon(ctx, a.AvatarPokemonID)
		if err != nil {
			return View{}, err
		}
		status := ""
		if ok {
			status = p.ImageStatus
		}
		_, thumb := pokemon.ImageURLs(s.imageBaseURL, a.AvatarPokemonID, status)
		v.AvatarImageURL = &thumb
	}
	return v, nil
}

// Get returns the appearance of userID; credit.ErrUnknownUser when the account
// is gone.
func (s *Service) Get(ctx context.Context, userID string) (View, error) {
	if _, ok, err := s.store.GetUser(ctx, userID); err != nil {
		return View{}, err
	} else if !ok {
		return View{}, credit.ErrUnknownUser
	}
	a, err := s.store.Appearance(ctx, userID)
	if err != nil {
		return View{}, err
	}
	plan, err := s.plans.CurrentPlan(ctx, userID)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, a, plan)
}

// Put stores next, whose frame, theme and icon are ids of the catalog or "".
// Only what changes is checked: something kept from a plan that ended is not an
// error. Errors: ErrPokemonNotFound, *PlanRequiredError, credit.ErrUnknownUser.
func (s *Service) Put(ctx context.Context, userID string, next db.Appearance) (View, error) {
	// The catalog only hides Pokémon, so this can be read before the transaction.
	listed := true
	if next.AvatarPokemonID != 0 {
		p, ok, err := s.store.FindPokemon(ctx, next.AvatarPokemonID)
		if err != nil {
			return View{}, err
		}
		listed = ok && p.Visible
	}
	var plan string
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		if ok, err := db.UserExistsTx(ctx, tx, userID); err != nil {
			return err
		} else if !ok {
			return credit.ErrUnknownUser
		}
		old, err := db.AppearanceTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		if !listed && next.AvatarPokemonID != old.AvatarPokemonID {
			return ErrPokemonNotFound
		}
		if plan, err = s.plans.CurrentPlanTx(ctx, tx, userID); err != nil {
			return err
		}
		needed := ""
		for _, c := range []struct {
			options  []Option
			old, new string
		}{
			{catalog.Frames, old.FrameID, next.FrameID},
			{catalog.Themes, old.ThemeID, next.ThemeID},
			{catalog.Icons, old.IconID, next.IconID},
		} {
			need, _ := requiredPlan(c.options, c.new) // "" (default) needs none
			if c.new != c.old && rank(need) > rank(plan) && rank(need) > rank(needed) {
				needed = need
			}
		}
		if needed != "" {
			return &PlanRequiredError{Plan: needed}
		}
		return db.PutAppearanceTx(ctx, tx, userID, next, s.clk.Now().UnixMilli())
	})
	if err != nil {
		return View{}, fmt.Errorf("put appearance: %w", err)
	}
	return s.view(ctx, next, plan)
}
