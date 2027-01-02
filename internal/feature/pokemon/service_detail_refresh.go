package pokemon

// Gọi PokeAPI và lưu vào DB, có người chờ hoặc làm ở nền.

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
