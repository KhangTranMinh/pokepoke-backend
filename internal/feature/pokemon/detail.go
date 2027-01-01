package pokemon

// Chi tiết Pokémon theo kiểu cache "stale-while-revalidate":
//   có bản lưu < 30 ngày   -> trả luôn
//   có bản lưu cũ hơn      -> vẫn trả luôn bản cũ, làm mới ở nền cho lần sau
//   chưa có                -> gọi PokeAPI, lưu, rồi trả (chỉ người đầu tiên phải chờ)
// Tương tự offline-first với Room trong app, chỉ khác là cache dùng chung cho mọi người dùng.

import (
	"context"
	"errors"
	"time"
)

// Detail cache timing (design.md §5.2).
const (
	// DetailTTL is how long a stored detail is served without a refresh.
	DetailTTL = 30 * 24 * time.Hour
	// fetchTimeout bounds one pokemon -> species -> chain fetch (the client
	// already retries each request; this caps the whole sequence).
	fetchTimeout = 60 * time.Second
	// refreshRetryAfter is the pause before a failed background refresh of the
	// same id is tried again, so a PokeAPI outage is not hammered by every
	// request for a stale detail.
	refreshRetryAfter = 5 * time.Minute
	// maxBackgroundRefreshes bounds concurrent background refreshes; a request
	// that finds the limit reached just serves the stored copy.
	maxBackgroundRefreshes = 4
)

// Errors of the detail use case; the handler maps them to api.md §7 codes.
var (
	// ErrPokemonNotFound: the id is not (or no longer) in the catalog, or PokeAPI says 404.
	ErrPokemonNotFound = errors.New("pokemon: not found")
	// ErrUpstream: PokeAPI failed and there is no stored copy to serve.
	ErrUpstream = errors.New("pokemon: upstream unavailable")
	errClosed   = errors.New("pokemon: service closed")
)

// Detail returns the detail of one Pokémon (design.md §5.2): a stored copy
// younger than DetailTTL as is, an older one immediately plus a background
// refresh, none by fetching from PokeAPI (deduplicated per id). PokeAPI
// failing with a stored copy serves the copy; without one it is ErrUpstream.
// Ids outside the visible catalog are ErrPokemonNotFound without calling
// PokeAPI; ErrNotReady if the catalog was never synced.
func (s *Service) Detail(ctx context.Context, id int64) (DetailView, error) {
	rec, ok, err := s.store.FindPokemon(ctx, id)
	if err != nil {
		return DetailView{}, err
	}
	if !ok || !rec.Visible {
		if !ok {
			if _, synced, err := s.store.CatalogSyncedAt(ctx); err != nil {
				return DetailView{}, err
			} else if !synced {
				return DetailView{}, ErrNotReady
			}
		}
		return DetailView{}, ErrPokemonNotFound
	}
	stored, has, err := s.store.GetDetail(ctx, id)
	if err != nil {
		return DetailView{}, err
	}
	switch {
	case !has:
		stored, err = s.await(ctx, id)
		if err != nil {
			return DetailView{}, err
		}
	case s.clock.Now().Sub(time.UnixMilli(stored.FetchedAt)) >= DetailTTL:
		s.refreshInBackground(id)
	}
	return s.view(ctx, rec, stored)
}
