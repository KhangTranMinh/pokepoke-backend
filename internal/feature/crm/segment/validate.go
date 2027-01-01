package segment

// Kiểm tra định nghĩa của nhóm. Chạy cả khi lưu lẫn khi đọc lại.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
)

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
