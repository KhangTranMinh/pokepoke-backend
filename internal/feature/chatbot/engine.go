// Package chatbot is the rule engine of the chatbot (docs/api.md §17): no AI, a
// question is matched against rules.json and answered from the stored Pokémon
// data. The Engine only reads; the Service charges the credit and stores the
// answer. Nothing here logs or keeps the text of a question.
package chatbot

// Luồng một câu hỏi: normalize.go (chuẩn hóa) -> question.go + typo.go (tìm tên / hệ / chỉ số) -> intent.go (chọn mẫu câu) ->
// reply.go + answers.go (dựng bubble, gợi ý). index.go giữ số liệu trong RAM. service.go (credit, chống gửi trùng, sự kiện) và
// http.go là phần /v1/chatbot; engine chỉ đọc.

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// refreshEvery is how often a request looks for changed Pokémon data.
const refreshEvery = 30 * time.Second

// Store is the data the index is built from (implemented by *db.DB).
type Store interface {
	ChatbotSignature(ctx context.Context) (db.ChatbotSignature, error)
	ChatbotCatalog(ctx context.Context) ([]db.ChatbotPokemon, error)
}

// Rand picks reply wordings and Pokémon. It must be safe for concurrent use.
type Rand interface{ IntN(n int) int }

type globalRand struct{}

func (globalRand) IntN(n int) int { return rand.IntN(n) } //nolint:gosec // wording of a reply, not a secret

// Engine answers questions. Safe for concurrent use.
type Engine struct {
	store        Store
	clock        clock.Clock
	rand         Rand
	log          *slog.Logger
	imageBaseURL string
	rules        *ruleSet

	// snap is swapped as a whole, so readers never wait for a reload once the
	// first index exists. mu makes one request at a time do the reload.
	snap      atomic.Pointer[snapshot]
	mu        sync.Mutex
	nextCheck atomic.Int64 // epoch millis
}

type snapshot struct {
	signature db.ChatbotSignature
	index     *index
}

// NewEngine loads the embedded rules; a broken rule file is an error, so the
// server does not start with it. imageBaseURL is PUBLIC_IMAGE_BASE_URL. rnd
// nil means a random source.
func NewEngine(store Store, clk clock.Clock, imageBaseURL string, rnd Rand, log *slog.Logger) (*Engine, error) {
	f, err := parseRules(rulesJSON)
	if err != nil {
		return nil, err
	}
	if rnd == nil {
		rnd = globalRand{}
	}
	return &Engine{
		store: store, clock: clk, rand: rnd, log: log, rules: newRuleSet(f),
		imageBaseURL: strings.TrimRight(imageBaseURL, "/"),
	}, nil
}

// current returns the index, reloading it first if the data changed.
func (e *Engine) current(ctx context.Context) (*index, error) {
	s := e.snap.Load()
	switch {
	case s == nil:
		e.mu.Lock()
	case e.clock.Now().UnixMilli() < e.nextCheck.Load() || !e.mu.TryLock():
		return s.index, nil
	}
	defer e.mu.Unlock()
	s = e.snap.Load()
	now := e.clock.Now()
	if s != nil && now.UnixMilli() < e.nextCheck.Load() {
		return s.index, nil
	}
	next, err := e.load(ctx, s)
	if err != nil {
		if s == nil {
			return nil, err
		}
		e.log.WarnContext(ctx, "chatbot index reload failed, keeping the old one", "error", err)
		next = s
	}
	e.snap.Store(next)
	// An empty catalog (before the first sync) is looked at again at once.
	if len(next.index.list) > 0 {
		e.nextCheck.Store(now.Add(refreshEvery).UnixMilli())
	}
	return next.index, nil
}

func (e *Engine) load(ctx context.Context, old *snapshot) (*snapshot, error) {
	// Read before the rows: a change in between is seen by the next check.
	sig, err := e.store.ChatbotSignature(ctx)
	if err != nil {
		return nil, fmt.Errorf("chatbot: %w", err)
	}
	if old != nil && old.signature == sig {
		return old, nil
	}
	rows, err := e.store.ChatbotCatalog(ctx)
	if err != nil {
		return nil, fmt.Errorf("chatbot: %w", err)
	}
	return &snapshot{signature: sig, index: buildIndex(rows, e.rules.file, e.imageBaseURL, e.log)}, nil
}

// Query is one message of the user.
type Query struct {
	Text    string
	Context string // Reply.Context of the previous answer, "" at first
	// Favourites returns the user's favourite ids, newest first. Nil means no
	// user (the dashboard preview): the answer asks to log in.
	Favourites func(ctx context.Context) ([]int64, error)
}

// Match says how a question was understood, for /admin/operations/chatbot. It contains the
// question: do not log or store it.
type Match struct {
	Normalised  string
	Pokemon     []string
	Type        string
	Stat        string
	Superlative string
	Pattern     string // the pattern or follow-up word that matched
	FromContext bool   // a Pokémon or the intent came from the context
	Typo        bool   // a name was guessed
}

// Answer answers one question. It only reads: the caller charges the credit
// (Reply.Chargeable) and stores the reply in its own transaction.
func (e *Engine) Answer(ctx context.Context, query Query) (Reply, error) {
	x, err := e.current(ctx)
	if err != nil {
		return Reply{}, err
	}
	c := e.rules.decodeContext(query.Context, x)
	q := e.rules.read(query.Text, x)
	d := e.rules.decide(q, c)
	reply, err := e.reply(ctx, x, q, d, c, query.Favourites)
	if err != nil {
		return Reply{}, err
	}
	words := make([]string, len(q.words))
	for i, t := range q.words {
		words[i] = t.s
	}
	m := Match{
		Normalised: strings.Join(words, " "), Type: d.typ, Stat: d.stat, Superlative: d.superlative,
		Pattern: d.pattern, FromContext: d.fromContext, Typo: q.fuzzy,
	}
	for _, id := range d.pokemon {
		m.Pokemon = append(m.Pokemon, x.byID[id].name)
	}
	reply.Match = m
	return reply, nil
}

// Intro is what a new chatbot shows (api.md §17.1).
func (e *Engine) Intro() (bubbles []Bubble, suggestions []string) {
	return []Bubble{{Type: BubbleText, Text: e.rules.file.Intro}}, slices.Clone(e.rules.file.FallbackSuggest)
}

// Rule describes one intent for /admin/operations/chatbot.
type Rule struct {
	Intent   string
	Examples []string
	Patterns []string
	Bubbles  []string
	Free     bool
}

// Rules lists the intents in the order they are tried.
func (e *Engine) Rules() []Rule {
	out := make([]Rule, len(e.rules.order))
	for i, in := range e.rules.order {
		out[i] = Rule{
			Intent: in.ID, Examples: slices.Clone(in.Examples), Patterns: slices.Clone(in.Patterns),
			Bubbles: slices.Clone(in.Bubbles), Free: in.Free,
		}
	}
	return out
}
