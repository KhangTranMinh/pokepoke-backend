// Package staff keeps the accounts of /admin that open one area each. The
// account of the environment file is not one of them: it opens everything and
// is the only one that manages these.
package staff

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Bounds of a password, in bytes: bcrypt reads no more than 72.
const (
	MinPassword = 8
	MaxPassword = 72
)

// hashCost is the one of the account of the environment file (secrets.sh
// gen-admin), so a sign-in takes as long for both.
const hashCost = 12

// What a form can get wrong.
var (
	ErrUsername = errors.New("use 3 to 32 characters: a-z, 0-9, dot, dash, underscore, starting with a letter or digit")
	ErrTaken    = errors.New("this username is taken")
	ErrArea     = errors.New("choose an area")
	ErrPassword = fmt.Errorf("use %d to %d characters", MinPassword, MaxPassword)
	ErrUnknown  = errors.New("there is no such account")
)

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	ListStaff(ctx context.Context) ([]db.StaffRow, error)
	GetStaff(ctx context.Context, username string) (db.Staff, bool, error)
	CreateStaff(ctx context.Context, s db.Staff) (bool, error)
	SetStaffPassword(ctx context.Context, username, hash string) (bool, error)
	DeleteStaff(ctx context.Context, username string) (bool, error)
}

// Service manages the accounts.
type Service struct {
	store Store
	admin string // the username of the environment file, which nobody else gets
	clk   clock.Clock
	log   *slog.Logger
}

// NewService builds the service.
func NewService(store Store, adminUsername string, clk clock.Clock, log *slog.Logger) *Service {
	return &Service{store: store, admin: adminUsername, clk: clk, log: log}
}

// Username is how a typed name is stored and looked up.
func Username(typed string) string { return strings.ToLower(strings.TrimSpace(typed)) }

// List lists the accounts, without their password hashes.
func (s *Service) List(ctx context.Context) ([]db.StaffRow, error) { return s.store.ListStaff(ctx) }

// Find reads the account of a typed name, for the sign-in; false when there is none.
func (s *Service) Find(ctx context.Context, typed string) (db.Staff, bool, error) {
	return s.store.GetStaff(ctx, Username(typed))
}

// Create adds an account that opens area (the folder name of a menu area).
func (s *Service) Create(ctx context.Context, typed, area, password, actor string) error {
	username := Username(typed)
	switch {
	case !usernameRe.MatchString(username):
		return ErrUsername
	case strings.EqualFold(username, s.admin):
		return ErrTaken
	case !slices.ContainsFunc(menu.Areas(), func(a menu.Area) bool { return a.Dir() == area }):
		return ErrArea
	}
	hash, err := hashOf(password)
	if err != nil {
		return err
	}
	created, err := s.store.CreateStaff(ctx, db.Staff{Username: username, Area: area, PasswordHash: hash, CreatedAt: s.clk.Now().UnixMilli(), CreatedBy: actor})
	if err != nil {
		return err
	}
	if !created {
		return ErrTaken
	}
	s.log.InfoContext(ctx, "admin: staff account created", "actor", actor, "username", username, "area", area)
	return nil
}

// SetPassword replaces the password of an account.
func (s *Service) SetPassword(ctx context.Context, username, password, actor string) error {
	hash, err := hashOf(password)
	if err != nil {
		return err
	}
	return s.changed(ctx, "password changed", username, actor)(s.store.SetStaffPassword(ctx, username, hash))
}

// Delete removes an account.
func (s *Service) Delete(ctx context.Context, username, actor string) error {
	return s.changed(ctx, "deleted", username, actor)(s.store.DeleteStaff(ctx, username))
}

// changed logs a change that found its account.
func (s *Service) changed(ctx context.Context, what, username, actor string) func(found bool, err error) error {
	return func(found bool, err error) error {
		if err != nil {
			return err
		}
		if !found {
			return ErrUnknown
		}
		s.log.InfoContext(ctx, "admin: staff account "+what, "actor", actor, "username", username)
		return nil
	}
}

func hashOf(password string) (string, error) {
	if len(password) < MinPassword || len(password) > MaxPassword {
		return "", ErrPassword
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), hashCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(h), nil
}
