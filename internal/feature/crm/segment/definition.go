// Package segment answers who a group of users is (docs/design.md §13.8,
// idea-crm.md §4): conditions joined by AND / OR, stored as versioned JSON,
// turned into SQL from a fixed list of pieces.
package segment

// Một nhóm = cây điều kiện. Node là NHÓM (match "all" = VÀ, "any" = HOẶC, items) hoặc ĐIỀU KIỆN (type, op, ...).
// Không có trường tự do nào đi vào SQL: type / op chọn mảnh SQL viết sẵn (sql.go), giá trị là tham số.
// Validate (validate.go) chạy cả khi lưu lẫn khi đọc lại, nên JSON lạ trong DB không bao giờ được chạy.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

// Version of the stored JSON. A change of meaning needs a new one.
const Version = 1

// Bounds of a definition.
const (
	MaxDepth      = 3 // groups inside groups, the top one included
	MaxConditions = 20
	MaxGroups     = 8
	MaxName       = 80 // characters
	maxJSON       = 8 << 10

	MaxTimes          = 1000
	MaxEventDays      = int(events.Retention / (24 * time.Hour)) // older events are deleted
	MaxRegisteredDays = 3650
	MaxCredit         = 1_000_000_000
)

// How a group joins its items.
const (
	MatchAll = "all" // AND
	MatchAny = "any" // OR
)

// Types of condition.
const (
	TypePlan       = "plan"
	TypeCredit     = "credit"
	TypePlatform   = "platform"
	TypeAppVersion = "app_version"
	TypeLanguage   = "language"
	TypeRegistered = "registered"
	TypeDid        = "did"
	TypeNotDone    = "not_done"
)

// Operators.
const (
	OpIs         = "is"
	OpIsNot      = "is_not"
	OpAtLeast    = "at_least"
	OpAtMost     = "at_most"
	OpExactly    = "exactly"
	OpBelow      = "below"
	OpOnOrAfter  = "on_or_after"
	OpBefore     = "before"
	OpWithinDays = "within_days"
	OpOlderDays  = "older_than_days"
)

// PlanNone is the value of a plan condition for accounts without a plan.
const PlanNone = "none"

const dayLayout = "2006-01-02"

// Node is a group (Match set) or a condition (Type set).
type Node struct {
	Match string `json:"match,omitempty"`
	Items []Node `json:"items,omitempty"`

	Type   string `json:"type,omitempty"`
	Op     string `json:"op,omitempty"`
	Value  string `json:"value,omitempty"`  // plan, platform, language, version, date
	Number int    `json:"number,omitempty"` // credit balance, days of registered
	Event  string `json:"event,omitempty"`  // a step of journey.Steps
	Times  int    `json:"times,omitempty"`  // did
	Days   int    `json:"days,omitempty"`   // did, not_done
}

// IsGroup reports whether n joins other nodes.
func (n Node) IsGroup() bool { return n.Type == "" }

// Definition is what a segment stores.
type Definition struct {
	Version int  `json:"version"`
	Root    Node `json:"root"`
}

// NewDefinition wraps root in the current version.
func NewDefinition(root Node) Definition { return Definition{Version: Version, Root: root} }

// ErrUnreadable is stored JSON that this version can not run.
var ErrUnreadable = errors.New("segment: the stored conditions can not be read")

// Decode reads stored or posted JSON. Unknown versions, fields, types and
// values are all errors: nothing is guessed.
func Decode(data string) (Definition, error) {
	var d Definition
	if len(data) > maxJSON {
		return d, fmt.Errorf("%w: too long", ErrUnreadable)
	}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return Definition{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Definition{}, fmt.Errorf("%w: text after the end", ErrUnreadable)
	}
	if err := d.Validate(); err != nil {
		return Definition{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return d, nil
}

// Encode checks d and returns its JSON.
func (d Definition) Encode() (string, error) {
	if err := d.Validate(); err != nil {
		return "", err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d); err != nil {
		return "", fmt.Errorf("encode segment: %w", err)
	}
	out := strings.TrimSuffix(b.String(), "\n")
	if len(out) > maxJSON {
		return "", ValidationError{{"r", "too many conditions to store"}}
	}
	return out, nil
}
