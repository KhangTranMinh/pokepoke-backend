package chatbot

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

//go:embed rules.json
var rulesJSON []byte

// Intent ids the code knows how to answer. rules.json may only use these.
const (
	intentCompare   = "compare"
	intentTypeCheck = "type_check"
	intentTop       = "top_by_stat"
	intentListType  = "list_by_type"
	intentEvolution = "evolution"
	intentBody      = "body"
	intentStat      = "single_stat"
	intentStats     = "stats"
	intentAbilities = "abilities"
	intentTypeOf    = "type_of"
	intentImage     = "image"
	intentFavourite = "favourites"
	intentRandom    = "random"
	intentInfo      = "info"
)

// Intent values of answers that come from no rule.
const (
	IntentAskPokemon    = "askPokemon"
	IntentNotUnderstood = "notUnderstood"
	IntentOutOfScope    = "outOfScope"
	// IntentInsufficientCredit replaces an answer the user cannot pay for.
	IntentInsufficientCredit = "insufficient_credit"
)

// Bubble types (docs/api.md §17.3).
const (
	BubbleText      = "text"
	BubbleImage     = "image"
	BubbleCard      = "pokemon_card"
	BubbleList      = "pokemon_list"
	BubbleStats     = "stats"
	BubbleEvolution = "evolution_chain"
	BubbleCompare   = "compare"
)

var bubbleTypes = []string{BubbleText, BubbleImage, BubbleCard, BubbleList, BubbleStats, BubbleEvolution, BubbleCompare}

// Intents that only reply with text; their ids need no code of their own.
var textOnlyIntents = []string{"unsupported_matchup", "unsupported_moves", "unsupported_location", "help", "thanks", "bye", "greeting"}

var dataIntents = []string{
	intentCompare, intentTypeCheck, intentTop, intentListType, intentEvolution, intentBody, intentStat, intentStats,
	intentAbilities, intentTypeOf, intentImage, intentFavourite, intentRandom, intentInfo,
}

// What the code reads of a question for each intent: needs must say exactly this.
var intentNeeds = map[string]map[string]int{
	intentCompare: {"pokemon": 2}, intentTypeCheck: {"pokemon": 1, "type": 1}, intentTop: {"superlative": 1},
	intentListType: {"type": 1}, intentEvolution: {"pokemon": 1}, intentBody: {"pokemon": 1},
	intentStat: {"pokemon": 1, "stat": 1}, intentStats: {"pokemon": 1}, intentAbilities: {"pokemon": 1},
	intentTypeOf: {"pokemon": 1}, intentImage: {"pokemon": 1}, intentInfo: {"pokemon": 1},
}

// Keys of PokeAPI the rules must use.
var (
	typeKeys = []string{"normal", "fire", "water", "electric", "grass", "ice", "fighting", "poison", "ground", "flying", "psychic", "bug", "rock", "ghost", "dragon", "dark", "steel", "fairy"}
	statKeys = []string{"hp", "attack", "defense", "special-attack", "special-defense", "speed"}
	// superlativeKeys also allow a leading "-" (smallest first).
	superlativeKeys = append([]string{"total", "height", "weight"}, statKeys...)
)

// Placeholders a reply or suggestion may use.
var placeholders = []string{
	"pokemon", "pokemon1", "pokemon2", "type", "type1", "types", "id", "statLabel", "statValue", "statTotal", "heightM",
	"weightKg", "abilities", "superlative", "typeSuffix", "result1", "result2", "nextEvolution", "rival", "verdict",
}

var placeholderRe = regexp.MustCompile(`\{([^{}]*)\}`)

// Number of wordings every answer needs.
const minVariants, maxVariants = 3, 4

// ruleFile is rules.json. Unknown fields are rejected so a typo cannot silently
// disable a rule.
type ruleFile struct {
	Version int `json:"version"`
	Engine  struct {
		Normalize []string `json:"normalize"`
		Steps     []string `json:"steps"`
		Matching  string   `json:"matching"`
		MaxWords  string   `json:"maxWords"`
		When      string   `json:"when"`
		FollowUp  string   `json:"followUp"`
		Accents   string   `json:"accents"`
		Fuzzy     struct {
			MinLength   int `json:"minLength"`
			MaxDistance struct {
				Short int `json:"5-6"`
				Long  int `json:"7+"`
			} `json:"maxDistance"`
			SameFirstLetter     bool   `json:"sameFirstLetter"`
			TranspositionCounts int    `json:"transpositionCountsAs"`
			Note                string `json:"note"`
		} `json:"fuzzy"`
	} `json:"engine"`
	Shortcuts             map[string]string   `json:"shortcuts"`
	PokemonNumberPrefixes []string            `json:"pokemonNumberPrefixes"`
	NameAliases           map[string]string   `json:"nameAliases"`
	DisplayNames          map[string]string   `json:"displayNames"`
	IgnoreWords           []string            `json:"ignoreWords"`
	TypePrefixes          []string            `json:"typePrefixes"`
	Types                 map[string][]string `json:"types"`
	TypeNote              string              `json:"typeNote"`
	Stats                 map[string][]string `json:"stats"`
	Superlatives          map[string][]string `json:"superlatives"`
	Labels                struct {
		Types        map[string]string `json:"types"`
		Stats        map[string]string `json:"stats"`
		Superlatives map[string]string `json:"superlatives"`
	} `json:"labels"`
	ScopeWords []string `json:"scopeWords"`
	Replies    struct {
		AskPokemon    []string `json:"askPokemon"`
		NotUnderstood []string `json:"notUnderstood"`
		OutOfScope    []string `json:"outOfScope"`
		LoginRequired []string `json:"loginRequired"`
		NoData        []string `json:"noData"`
		NoResults     []string `json:"noResults"`
	} `json:"replies"`
	Intro              string            `json:"intro"`
	FallbackSuggest    []string          `json:"fallbackSuggest"`
	BubbleTypes        map[string]string `json:"bubbleTypes"`
	Intents            []intentRule      `json:"intents"`
	NegativeExamples   []negativeExample `json:"negativeExamples"`
	ConversationsTests []conversation    `json:"conversationExamples"`
}

type intentRule struct {
	ID           string         `json:"id"`
	Needs        map[string]int `json:"needs"`
	Patterns     []string       `json:"patterns"`
	FollowUp     []string       `json:"followUp"`
	FillAlways   bool           `json:"fillAlways"`
	Replies      []string       `json:"replies"`
	EmptyReplies []string       `json:"emptyReplies"`
	Bubbles      []string       `json:"bubbles"`
	Suggest      []string       `json:"suggest"`
	Examples     []string       `json:"examples"`
	When         map[string]int `json:"when"`
	MaxWords     int            `json:"maxWords"`
	Login        bool           `json:"login"`
	Free         bool           `json:"free"`
}

type negativeExample struct {
	Text   string `json:"text"`
	Expect string `json:"expect"`
}

type conversation struct {
	Turns []struct {
		Text    string `json:"text"`
		Expect  string `json:"expect"`
		Pokemon string `json:"pokemon"`
	} `json:"turns"`
}

// parseRules decodes and validates a rule file. Every error names what is wrong.
func parseRules(raw []byte) (*ruleFile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f ruleFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("chatbot rules: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("chatbot rules: data after the rule object")
	}
	if err := f.validate(); err != nil {
		return nil, fmt.Errorf("chatbot rules: %w", err)
	}
	return &f, nil
}

func (f *ruleFile) validate() error {
	fz := f.Engine.Fuzzy
	if fz.MinLength < 3 || fz.MaxDistance.Short < 0 || fz.MaxDistance.Long < 0 || fz.MaxDistance.Long > 3 {
		return errors.New("engine.fuzzy: minLength must be >= 3 and distances 0..3")
	}
	if len(f.Intents) == 0 {
		return errors.New("no intents")
	}
	seen := map[string]bool{}
	for _, in := range f.Intents {
		if err := f.validateIntent(in); err != nil {
			return fmt.Errorf("intent %q: %w", in.ID, err)
		}
		if seen[in.ID] {
			return fmt.Errorf("intent %q: defined twice", in.ID)
		}
		seen[in.ID] = true
	}
	for _, id := range append(slices.Clone(dataIntents), textOnlyIntents...) {
		if !seen[id] {
			return fmt.Errorf("intent %q: missing", id)
		}
	}
	for name, list := range map[string][]string{
		"askPokemon": f.Replies.AskPokemon, "notUnderstood": f.Replies.NotUnderstood, "outOfScope": f.Replies.OutOfScope,
		"loginRequired": f.Replies.LoginRequired, "noData": f.Replies.NoData, "noResults": f.Replies.NoResults,
	} {
		if err := checkVariants(list); err != nil {
			return fmt.Errorf("replies.%s: %w", name, err)
		}
	}
	if f.Intro == "" || len(f.FallbackSuggest) == 0 {
		return errors.New("intro and fallbackSuggest are required")
	}
	return f.validateWords()
}

func (f *ruleFile) validateIntent(in intentRule) error {
	if !slices.Contains(dataIntents, in.ID) && !slices.Contains(textOnlyIntents, in.ID) {
		return errors.New("unknown id (the code cannot answer it)")
	}
	if slices.Contains(textOnlyIntents, in.ID) && !slices.Equal(in.Bubbles, []string{BubbleText}) {
		return errors.New("a text intent has exactly one text bubble")
	}
	if len(in.Bubbles) == 0 || in.Bubbles[0] != BubbleText {
		return errors.New("bubbles must start with text")
	}
	for _, b := range in.Bubbles {
		if !slices.Contains(bubbleTypes, b) {
			return fmt.Errorf("unknown bubble %q", b)
		}
	}
	if !maps.Equal(in.Needs, intentNeeds[in.ID]) {
		return fmt.Errorf("needs %v, want %v", in.Needs, intentNeeds[in.ID])
	}
	for k, n := range in.When {
		if k != "pokemon" || n < 0 {
			return fmt.Errorf("bad when %q: %d", k, n)
		}
	}
	if len(in.Patterns) == 0 && len(in.Needs) == 0 {
		return errors.New("no patterns and no needs would match everything")
	}
	for _, p := range append(slices.Clone(in.Patterns), in.FollowUp...) {
		if p == "" || p != plain(p) {
			return fmt.Errorf("pattern %q is not normalised (want %q)", p, plain(p))
		}
	}
	if err := checkVariants(in.Replies); err != nil {
		return fmt.Errorf("replies: %w", err)
	}
	if len(in.EmptyReplies) > 0 || in.ID == intentEvolution || in.ID == intentFavourite {
		if err := checkVariants(in.EmptyReplies); err != nil {
			return fmt.Errorf("emptyReplies: %w", err)
		}
	}
	for _, s := range in.Suggest {
		if err := checkText(s); err != nil {
			return fmt.Errorf("suggest: %w", err)
		}
	}
	return nil
}

func (f *ruleFile) validateWords() error {
	groups := []struct {
		name    string
		m       map[string][]string
		labels  map[string]string
		allowed []string
	}{
		{"types", f.Types, f.Labels.Types, typeKeys},
		{"stats", f.Stats, f.Labels.Stats, statKeys},
		{"superlatives", f.Superlatives, f.Labels.Superlatives, superlativeKeys},
	}
	for _, g := range groups {
		for key, phrases := range g.m {
			k := key
			if g.name == "superlatives" {
				k = strings.TrimPrefix(key, "-")
			}
			if !slices.Contains(g.allowed, k) {
				return fmt.Errorf("%s: unknown key %q", g.name, key)
			}
			if len(phrases) == 0 || slices.ContainsFunc(phrases, func(p string) bool { return plain(p) == "" }) {
				return fmt.Errorf("%s.%s: empty phrase", g.name, key)
			}
			// Suggestions use the label, so it must be understood again.
			label := g.labels[key]
			if label == "" || !slices.ContainsFunc(phrases, func(p string) bool { return strings.EqualFold(p, label) }) {
				return fmt.Errorf("labels.%s.%s: %q is not one of its phrases", g.name, key, label)
			}
		}
		if g.name != "superlatives" && len(g.m) != len(g.allowed) {
			return fmt.Errorf("%s: want every key of %v", g.name, g.allowed)
		}
	}
	for _, s := range f.FallbackSuggest {
		if err := checkText(s); err != nil {
			return fmt.Errorf("fallbackSuggest: %w", err)
		}
	}
	for k, v := range f.Shortcuts {
		if k != plain(k) || strings.Contains(k, " ") || v == "" || v != plain(v) {
			return fmt.Errorf("shortcuts: bad entry %q", k)
		}
	}
	for k, v := range f.NameAliases {
		if k != plain(k) || v == "" {
			return fmt.Errorf("nameAliases: bad entry %q", k)
		}
	}
	return nil
}

func checkVariants(list []string) error {
	if len(list) < minVariants || len(list) > maxVariants {
		return fmt.Errorf("want %d..%d variants, got %d", minVariants, maxVariants, len(list))
	}
	for _, s := range list {
		if err := checkText(s); err != nil {
			return err
		}
	}
	return nil
}

func checkText(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("empty text")
	}
	for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
		if !slices.Contains(placeholders, m[1]) {
			return fmt.Errorf("unknown placeholder %q in %q", m[0], s)
		}
	}
	return nil
}
