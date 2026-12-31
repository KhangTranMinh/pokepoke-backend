package pokemon

// Chi tiết Pokémon theo kiểu cache "stale-while-revalidate":
//   có bản lưu < 30 ngày   -> trả luôn
//   có bản lưu cũ hơn      -> vẫn trả luôn bản cũ, làm mới ở nền cho lần sau
//   chưa có                -> gọi PokeAPI, lưu, rồi trả (chỉ người đầu tiên phải chờ)
// Tương tự offline-first với Room trong app, chỉ khác là cache dùng chung cho mọi người dùng.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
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
	// timeLayout is fetchedAt on the wire: ISO-8601 UTC, second precision.
	timeLayout = "2006-01-02T15:04:05Z"
)

// Errors of the detail use case; the handler maps them to api.md §7 codes.
var (
	// ErrPokemonNotFound: the id is not (or no longer) in the catalog, or PokeAPI says 404.
	ErrPokemonNotFound = errors.New("pokemon: not found")
	// ErrUpstream: PokeAPI failed and there is no stored copy to serve.
	ErrUpstream = errors.New("pokemon: upstream unavailable")
	errClosed   = errors.New("pokemon: service closed")
)

// DetailView is the GET /v1/pokemon/{id} response (api.md §3.2).
type DetailView struct {
	ID               int64                `json:"id"`
	Name             string               `json:"name"`
	ImageURL         string               `json:"imageUrl"`
	ThumbnailURL     string               `json:"thumbnailUrl"`
	HeightDecimeters int                  `json:"heightDecimeters"`
	WeightHectograms int                  `json:"weightHectograms"`
	BaseExperience   int                  `json:"baseExperience"`
	Types            []string             `json:"types"`
	Abilities        []pokeapi.DetailAbil `json:"abilities"`
	Stats            []pokeapi.DetailStat `json:"stats"`
	EvolutionChain   EvolutionView        `json:"evolutionChain"`
	FetchedAt        string               `json:"fetchedAt"`
}

// EvolutionView is one node of the evolution tree with list-style Pokémon info.
type EvolutionView struct {
	Pokemon   Item               `json:"pokemon"`
	Condition *pokeapi.Condition `json:"condition"`
	EvolvesTo []EvolutionView    `json:"evolvesTo"`
}

// background owns everything that outlives a request: the singleflight group,
// background refreshes and their bookkeeping. close stops and awaits all of it.
//
// Những việc sống lâu hơn request sinh ra nó. Giống việc phải chạy ở applicationScope thay vì viewModelScope.
// wg (WaitGroup) đếm việc đang chạy để lúc tắt server chờ hết; mu (Mutex) bảo vệ các trường bên dưới nó.
type background struct {
	ctx    context.Context
	cancel context.CancelFunc
	flight singleflight.Group
	sem    chan struct{}

	mu      sync.Mutex
	closed  bool
	wg      sync.WaitGroup
	refresh map[int64]refreshState
}

type refreshState struct {
	running bool
	retryAt time.Time
}

func (b *background) init() {
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.sem = make(chan struct{}, maxBackgroundRefreshes)
	b.refresh = map[int64]refreshState{}
}

// begin registers one unit of background work; false once closed.
func (b *background) begin() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.wg.Add(1)
	return true
}

// Close stops background work (cancelling in-flight PokeAPI calls) and waits
// for it. Call it before closing the database. Safe to call more than once.
func (s *Service) Close() {
	s.bg.mu.Lock()
	s.bg.closed = true
	s.bg.mu.Unlock()
	s.bg.cancel()
	s.bg.wg.Wait()
}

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

// await fetches and stores the detail of id through the singleflight group and
// waits for it, or for ctx. The fetch itself is detached from ctx (one caller
// leaving must not fail the others) and bounded by fetchTimeout and Close.
//
// singleflight: 10 người cùng mở một Pokémon chưa có cache thì chỉ gọi PokeAPI MỘT lần, cả 10 dùng chung kết quả.
// Giống nhiều coroutine cùng await một Deferred.
func (s *Service) await(ctx context.Context, id int64) (db.DetailRecord, error) {
	ch := s.bg.flight.DoChan(strconv.FormatInt(id, 10), func() (any, error) { return s.fetchStore(id) })
	select {
	case <-ctx.Done():
		return db.DetailRecord{}, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return db.DetailRecord{}, classifyFetchErr(res.Err)
		}
		return res.Val.(db.DetailRecord), nil
	}
}

func classifyFetchErr(err error) error {
	switch {
	case errors.Is(err, pokeapi.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrPokemonNotFound, err)
	case errors.Is(err, errClosed):
		return err
	default:
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
}

// fetchStore fetches the detail from PokeAPI, stamps fetchedAt from the Clock
// and stores payload + pokemon.types in one transaction.
func (s *Service) fetchStore(id int64) (db.DetailRecord, error) {
	if !s.bg.begin() {
		return db.DetailRecord{}, errClosed
	}
	defer s.bg.wg.Done()
	ctx, cancel := context.WithTimeout(s.bg.ctx, fetchTimeout)
	defer cancel()

	d, err := s.catalog.FetchDetail(ctx, int(id))
	if err != nil {
		return db.DetailRecord{}, err
	}
	now := s.clock.Now()
	d.FetchedAt = now.UTC()
	if d.Types == nil {
		d.Types = []string{}
	}
	payload, err := json.Marshal(d)
	if err != nil {
		return db.DetailRecord{}, fmt.Errorf("encode detail %d: %w", id, err)
	}
	types, err := json.Marshal(d.Types)
	if err != nil {
		return db.DetailRecord{}, fmt.Errorf("encode types %d: %w", id, err)
	}
	rec := db.DetailRecord{Payload: string(payload), FetchedAt: now.UnixMilli()}
	if err := s.store.SaveDetail(ctx, id, rec.Payload, rec.FetchedAt, string(types)); err != nil {
		return db.DetailRecord{}, err
	}
	return rec, nil
}

// refreshInBackground refreshes a stale detail without blocking the request.
// At most one refresh per id runs, at most maxBackgroundRefreshes overall, a
// failed id waits refreshRetryAfter, and Close stops them all.
func (s *Service) refreshInBackground(id int64) {
	now := s.clock.Now()
	b := &s.bg
	b.mu.Lock()
	st := b.refresh[id]
	if b.closed || st.running || now.Before(st.retryAt) {
		b.mu.Unlock()
		return
	}
	select {
	// select có default = thử, không được thì đi tiếp ngay (như tryAcquire). Hết chỗ thì bỏ qua lần làm mới này.
	case b.sem <- struct{}{}:
	default:
		b.mu.Unlock()
		return
	}
	b.refresh[id] = refreshState{running: true}
	b.wg.Add(1)
	b.mu.Unlock()

	go func() {
		defer b.wg.Done()
		_, err := s.fetchStoreShared(id)
		b.mu.Lock()
		if err != nil {
			b.refresh[id] = refreshState{retryAt: s.clock.Now().Add(refreshRetryAfter)}
		} else {
			delete(b.refresh, id)
		}
		b.mu.Unlock()
		<-b.sem
		if err != nil && !errors.Is(err, errClosed) {
			s.log.Warn("detail refresh failed, keeping stored copy", "pokemonId", id, "error", err)
		}
	}()
}

// fetchStoreShared joins the singleflight group like request-path fetches do.
func (s *Service) fetchStoreShared(id int64) (db.DetailRecord, error) {
	v, err, _ := s.bg.flight.Do(strconv.FormatInt(id, 10), func() (any, error) { return s.fetchStore(id) })
	if err != nil {
		return db.DetailRecord{}, err
	}
	return v.(db.DetailRecord), nil
}

// view builds the response: stored payload + image URLs from the pokemon
// table + evolution nodes enriched with images and types. Nodes whose id is
// not in the catalog keep their name and get the placeholder and no types.
//
// Payload trong DB không chứa URL ảnh. URL ghép lúc trả lời, nên ảnh vừa tải xong là response đổi theo ngay.
func (s *Service) view(ctx context.Context, rec db.PokemonRecord, stored db.DetailRecord) (DetailView, error) {
	var d pokeapi.Detail
	if err := json.Unmarshal([]byte(stored.Payload), &d); err != nil {
		return DetailView{}, fmt.Errorf("decode stored detail %d: %w", rec.ID, err)
	}
	img, thumb := s.imageURLs(rec.ListedPokemon)
	fetched := time.UnixMilli(stored.FetchedAt)
	if stored.FetchedAt <= 0 {
		fetched = s.clock.Now() // never answer with the zero time
	}
	cache := map[int]db.ListedPokemon{}
	chain, err := s.evolutionView(ctx, d.EvolutionChain, cache)
	if err != nil {
		return DetailView{}, err
	}
	return DetailView{
		ID: rec.ID, Name: rec.Name, ImageURL: img, ThumbnailURL: thumb,
		HeightDecimeters: d.HeightDecimeters, WeightHectograms: d.WeightHectograms, BaseExperience: d.BaseExperience,
		Types: nonNil(d.Types), Abilities: nonNil(d.Abilities), Stats: nonNil(d.Stats),
		EvolutionChain: chain,
		FetchedAt:      fetched.UTC().Format(timeLayout),
	}, nil
}

func (s *Service) evolutionView(ctx context.Context, n pokeapi.EvolutionNode, cache map[int]db.ListedPokemon) (EvolutionView, error) {
	row, ok := cache[n.Pokemon.ID]
	if !ok {
		rec, found, err := s.store.FindPokemon(ctx, int64(n.Pokemon.ID))
		if err != nil {
			return EvolutionView{}, err
		}
		row = rec.ListedPokemon
		if !found {
			row = db.ListedPokemon{ID: int64(n.Pokemon.ID), Types: "[]", ImageStatus: "pending"}
		}
		cache[n.Pokemon.ID] = row
	}
	img, thumb := s.imageURLs(row)
	v := EvolutionView{
		Pokemon:   Item{ID: row.ID, Name: n.Pokemon.Name, ImageURL: img, ThumbnailURL: thumb, Types: parseTypes(row.Types)},
		Condition: n.Condition,
		EvolvesTo: make([]EvolutionView, 0, len(n.EvolvesTo)),
	}
	for _, c := range n.EvolvesTo {
		cv, err := s.evolutionView(ctx, c, cache)
		if err != nil {
			return EvolutionView{}, err
		}
		v.EvolvesTo = append(v.EvolvesTo, cv)
	}
	return v, nil
}

// Slice nil được encode thành `null`; app mong nhận mảng, nên đổi thành [] để không vỡ kiểu List<T> non-null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
