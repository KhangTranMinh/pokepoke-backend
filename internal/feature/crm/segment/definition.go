// Package segment answers who a group of users is (docs/design.md §13.8,
// idea-crm.md §4): conditions joined by AND / OR, stored as versioned JSON,
// turned into SQL from a fixed list of pieces.
package segment

// Một nhóm = cây điều kiện. Node là NHÓM (match "all" = VÀ, "any" = HOẶC, items) hoặc ĐIỀU KIỆN (type, op, ...).
// Không có trường tự do nào đi vào SQL: type / op chọn mảnh SQL viết sẵn (sql.go), giá trị là tham số.
// Validate chạy cả khi lưu lẫn khi đọc lại, nên JSON lạ trong DB không bao giờ được chạy.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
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

// Choice is a value of a condition and its words.
type Choice struct{ Value, Label string }

// Types lists the condition types in the order they are offered.
func Types() []Choice {
	return []Choice{
		{TypePlan, "Plan"}, {TypeCredit, "Credit balance"}, {TypePlatform, "Platform"}, {TypeAppVersion, "App version"},
		{TypeLanguage, "Language"}, {TypeRegistered, "Registration date"}, {TypeDid, "Has done"}, {TypeNotDone, "Has not done"},
	}
}

// Ops lists the operators of a type; did and not_done have none.
func Ops(typ string) []Choice {
	switch typ {
	case TypePlan, TypePlatform, TypeLanguage:
		return []Choice{{OpIs, "is"}, {OpIsNot, "is not"}}
	case TypeCredit:
		return []Choice{{OpAtLeast, "at least"}, {OpAtMost, "at most"}, {OpExactly, "exactly"}}
	case TypeAppVersion:
		return []Choice{{OpAtLeast, "at least"}, {OpBelow, "below"}, {OpExactly, "exactly"}}
	case TypeRegistered:
		return []Choice{{OpWithinDays, "in the last N days"}, {OpOlderDays, "more than N days ago"}, {OpOnOrAfter, "on or after the date"}, {OpBefore, "before the date"}}
	}
	return nil
}

// Values lists the fixed values of a type, nil when the value is typed.
func Values(typ string) []Choice {
	switch typ {
	case TypePlan:
		return []Choice{{PlanNone, "no plan"}, {payment.PlanMonthly, "monthly"}, {payment.PlanYearly, "yearly"}}
	case TypePlatform:
		return []Choice{{"android", "Android"}, {"ios", "iOS"}}
	case TypeLanguage:
		return []Choice{{"vi", "Vietnamese"}, {"en", "English"}}
	}
	return nil
}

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

// Problem is one thing wrong with a definition. Path is the place of the node:
// "r" is the top group, "r.1.0" the first item of its second item.
type Problem struct{ Path, Message string }

// ValidationError is every problem found.
type ValidationError []Problem

func (e ValidationError) Error() string {
	parts := make([]string, len(e))
	for i, p := range e {
		parts[i] = p.Path + ": " + p.Message
	}
	return "segment: invalid definition: " + strings.Join(parts, "; ")
}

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

type checker struct {
	problems   ValidationError
	conditions int
	groups     int
}

func (c *checker) add(path, format string, args ...any) {
	c.problems = append(c.problems, Problem{path, fmt.Sprintf(format, args...)})
}

// Validate reports every problem of d as a ValidationError.
func (d Definition) Validate() error {
	c := &checker{}
	switch {
	case d.Version != Version:
		c.add("r", "unknown version %d", d.Version)
	case !d.Root.IsGroup():
		c.add("r", "the top must be a group")
	default:
		c.group(d.Root, "r", 1)
	}
	if c.conditions > MaxConditions {
		c.add("r", "at most %d conditions, not %d", MaxConditions, c.conditions)
	}
	if c.groups > MaxGroups {
		c.add("r", "at most %d groups, not %d", MaxGroups, c.groups)
	}
	if len(c.problems) > 0 {
		return c.problems
	}
	return nil
}

func (c *checker) group(n Node, path string, depth int) {
	c.groups++
	if n.Type != "" || n.Op != "" || n.Value != "" || n.Number != 0 || n.Event != "" || n.Times != 0 || n.Days != 0 {
		c.add(path, "a group has only a match and items")
	}
	if n.Match != MatchAll && n.Match != MatchAny {
		c.add(path, "match must be all or any")
	}
	switch {
	case depth > MaxDepth:
		c.add(path, "groups can be nested %d deep at most", MaxDepth)
		return
	case len(n.Items) == 0:
		c.add(path, "an empty group is not allowed: add a condition or remove the group")
	case len(n.Items) > MaxConditions:
		c.add(path, "too many items in one group")
		return
	}
	for i, item := range n.Items {
		p := fmt.Sprintf("%s.%d", path, i)
		if item.IsGroup() {
			c.group(item, p, depth+1)
		} else {
			c.condition(item, p)
		}
	}
}

func isChoice(list []Choice, v string) bool {
	return slices.ContainsFunc(list, func(c Choice) bool { return c.Value == v })
}

// fields says which fields a condition may carry: the others must be empty, so
// that the stored JSON means only one thing.
type fields struct{ op, value, number, event, times, days bool }

func (c *checker) condition(n Node, path string) {
	c.conditions++
	if n.Match != "" || n.Items != nil {
		c.add(path, "a condition has no match or items")
	}
	var f fields
	switch n.Type {
	case TypePlan, TypePlatform, TypeLanguage:
		f = fields{op: true, value: true}
		if !isChoice(Values(n.Type), n.Value) {
			c.add(path, "choose a value from the list")
		}
	case TypeCredit:
		f = fields{op: true, number: true}
		if n.Number < 0 || n.Number > MaxCredit {
			c.add(path, "the balance must be 0 to %d", MaxCredit)
		}
	case TypeAppVersion:
		f = fields{op: true, value: true}
		if v, ok := appconfig.ParseVersion(n.Value); !ok || fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) != n.Value {
			c.add(path, "write a version like 1.4.0")
		}
	case TypeRegistered:
		switch n.Op {
		case OpOnOrAfter, OpBefore:
			f = fields{op: true, value: true}
			if t, err := time.Parse(dayLayout, n.Value); err != nil || t.Year() < 2000 || t.Year() > 2999 {
				c.add(path, "choose a date")
			}
		default:
			f = fields{op: true, number: true}
			if n.Number < 1 || n.Number > MaxRegisteredDays {
				c.add(path, "days must be 1 to %d", MaxRegisteredDays)
			}
		}
	case TypeDid, TypeNotDone:
		f = fields{event: true, days: true, times: n.Type == TypeDid}
		if !slices.Contains(journey.Steps(), n.Event) {
			c.add(path, "choose an event from the list")
		}
		switch {
		case n.Days > MaxEventDays:
			c.add(path, "events are kept %d days: a condition can not look further back", MaxEventDays)
		case n.Days < 1:
			c.add(path, "days must be 1 to %d", MaxEventDays)
		}
		if n.Type == TypeDid && (n.Times < 1 || n.Times > MaxTimes) {
			c.add(path, "times must be 1 to %d", MaxTimes)
		}
	default:
		c.add(path, "unknown type of condition")
		return
	}
	if f.op && !isChoice(Ops(n.Type), n.Op) {
		c.add(path, "unknown comparison")
	}
	if (!f.op && n.Op != "") || (!f.value && n.Value != "") || (!f.number && n.Number != 0) ||
		(!f.event && n.Event != "") || (!f.times && n.Times != 0) || (!f.days && n.Days != 0) {
		c.add(path, "has a field that does not belong to it")
	}
}

// ValidName checks the name of a segment.
func ValidName(name string) error {
	switch n := utf8.RuneCountInString(name); {
	case strings.TrimSpace(name) == "":
		return errors.New("give the segment a name")
	case n > MaxName:
		return fmt.Errorf("a name has at most %d characters", MaxName)
	case !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return errors.New("a name has no control characters")
	}
	return nil
}

// Describe is n in words.
func Describe(n Node) string {
	if n.IsGroup() {
		parts := make([]string, len(n.Items))
		for i, item := range n.Items {
			parts[i] = Describe(item)
			if item.IsGroup() {
				parts[i] = "(" + parts[i] + ")"
			}
		}
		join := " AND "
		if n.Match == MatchAny {
			join = " OR "
		}
		return strings.Join(parts, join)
	}
	word := func(list []Choice, v string) string {
		for _, c := range list {
			if c.Value == v {
				return c.Label
			}
		}
		return v
	}
	switch n.Type {
	case TypePlan, TypePlatform, TypeLanguage:
		return fmt.Sprintf("%s %s %s", strings.ToLower(word(Types(), n.Type)), word(Ops(n.Type), n.Op), word(Values(n.Type), n.Value))
	case TypeCredit:
		return fmt.Sprintf("credit %s %d", word(Ops(n.Type), n.Op), n.Number)
	case TypeAppVersion:
		return fmt.Sprintf("app version %s %s", word(Ops(n.Type), n.Op), n.Value)
	case TypeRegistered:
		switch n.Op {
		case OpWithinDays:
			return fmt.Sprintf("registered in the last %d days", n.Number)
		case OpOlderDays:
			return fmt.Sprintf("registered more than %d days ago", n.Number)
		case OpBefore:
			return "registered before " + n.Value
		}
		return "registered on or after " + n.Value
	case TypeDid:
		return fmt.Sprintf("did %s at least %d× in %d days", journey.Label(n.Event), n.Times, n.Days)
	case TypeNotDone:
		return fmt.Sprintf("did not do %s in %d days", journey.Label(n.Event), n.Days)
	}
	return "unknown condition"
}
