package segment

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

// tree turns bytes and a string into a definition that may or may not be valid.
type tree struct {
	data []byte
	text string
}

func (t *tree) next(n int) int {
	if len(t.data) == 0 {
		return 0
	}
	v := int(t.data[0]) % n
	t.data = t.data[1:]
	return v
}

func (t *tree) pick(list []Choice) string {
	i := t.next(len(list) + 1)
	if i == len(list) {
		return t.text
	}
	return list[i].Value
}

func (t *tree) node(depth int) Node {
	if depth < 4 && (depth == 1 || t.next(4) == 0) {
		n := Node{Match: []string{MatchAll, MatchAny}[t.next(2)]}
		for range t.next(4) + 1 {
			n.Items = append(n.Items, t.node(depth+1))
		}
		return n
	}
	n := Node{Type: t.pick(Types())}
	n.Op = t.pick(Ops(n.Type))
	switch n.Type {
	case TypeDid, TypeNotDone:
		n.Op, n.Event, n.Days = "", journey.Steps()[t.next(len(journey.Steps()))], t.next(100)
		if t.next(8) == 0 {
			n.Event = t.text
		}
		if n.Type == TypeDid {
			n.Times = t.next(5)
		}
	case TypeCredit:
		n.Number = t.next(200)
	case TypeRegistered:
		if n.Op == OpBefore || n.Op == OpOnOrAfter {
			n.Value = []string{"2026-01-02", t.text}[t.next(2)]
		} else {
			n.Number = t.next(100)
		}
	case TypeAppVersion:
		n.Value = []string{"1.2.3", t.text}[t.next(2)]
	default:
		n.Value = t.pick(Values(n.Type))
	}
	return n
}

// Every literal the builder may write.
var literals = []string{"''", "'$.screen'", "'$.kind'"}

var quoted = regexp.MustCompile(`'[^']*'`)

// The builder never yields invalid SQL and never puts a value into the text.
func FuzzSegment(f *testing.F) {
	fx := people(f)
	f.Add([]byte{0, 3, 0, 0, 0, 1, 1, 1, 6, 2, 7, 3}, "x' OR 1=1 --")
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, `"; DROP TABLE users; ?`)
	for i := range byte(len(Types())) {
		f.Add([]byte{0, 0, i + 1, i, 1, 2, 3, 4}, "9.9.9")
	}
	f.Fuzz(func(t *testing.T, data []byte, text string) {
		d := NewDefinition((&tree{data, text}).node(1))
		q, err := compile(d, now, []string{"1.2.3", "2.0.0", text})
		if err != nil {
			return
		}
		stored, err := d.Encode()
		if err != nil {
			return // too long to store
		}
		back, err := Decode(stored)
		if err != nil {
			t.Fatal(stored, err)
		}
		if strings.Count(q.Where, "?") != len(q.Args) {
			t.Fatal("placeholders and values differ", q.Where, q.Args)
		}
		for _, l := range quoted.FindAllString(q.Where, -1) {
			if !slices.Contains(literals, l) {
				t.Fatal("a literal that is not fixed", l, q.Where)
			}
		}
		// The text depends on the shape only, never on the values.
		if other, err := compile(back, now.Add(day), nil); err != nil || other.Where != q.Where {
			t.Fatal("the SQL depends on values", err, q.Where, other.Where)
		}
		var n int
		if err := fx.db.Read.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM users u WHERE "+q.Where, q.Args...).Scan(&n); err != nil {
			t.Fatal("invalid SQL", err, q.Where)
		}
	})
}

// Raw JSON: what is accepted is what was checked.
func FuzzSegmentJSON(f *testing.F) {
	f.Add(`{"version":1,"root":{"match":"all","items":[{"type":"plan","op":"is","value":"monthly"}]}}`)
	f.Add(`{"version":1,"root":{"match":"any","items":[{"type":"did","event":"screen:cart","times":2,"days":7}]}}`)
	f.Fuzz(func(t *testing.T, data string) {
		d, err := Decode(data)
		if err != nil {
			return
		}
		if _, err := compile(d, now, nil); err != nil {
			t.Fatal(data, err)
		}
	})
}
