package admin

// Form của /admin/segments chạy được không cần JavaScript: cả cây điều kiện nằm trong các ô "n.<đường dẫn>.<trường>", nút
// thêm / bớt gửi lại form và server dựng lại. Giá trị giữ nguyên dạng chữ đã gõ để form bị từ chối không mất gì.

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/segment"
)

const (
	segRoot  = "r"
	segGroup = "group" // the type of a group in the form
	// maxFormNodes bounds what is read from a posted form.
	maxFormNodes = segment.MaxConditions + segment.MaxGroups + 8
)

// segNode is a group or condition as the form has it.
type segNode struct {
	Type, Match, Op, Value, Number, Event, Times, Days string
	Items                                              []*segNode

	// set before rendering
	Path                             string
	Errors                           []string
	Label                            string
	Ops, Values, Events, Matches, Ad []option
	CanGroup, Root                   bool
}

// IsGroup is used by the template.
func (n *segNode) IsGroup() bool { return n.Type == segGroup }

// readSegNode reads the node at path, nil when the form has none. left bounds
// the nodes; false = the form is not one this page made.
func readSegNode(form url.Values, path string, depth int, left *int) (*segNode, bool) {
	field := func(name string) string { return strings.TrimSpace(form.Get("n." + path + "." + name)) }
	typ := field("type")
	if typ == "" {
		return nil, true
	}
	if *left--; *left < 0 || depth > segment.MaxDepth+1 {
		return nil, false
	}
	n := &segNode{Type: typ, Match: field("match"), Op: field("op"), Value: field("value"), Number: field("number"),
		Event: field("event"), Times: field("times"), Days: field("days")}
	if typ != segGroup {
		return n, choiceHas(segment.Types(), typ)
	}
	for i := 0; ; i++ {
		child, ok := readSegNode(form, path+"."+strconv.Itoa(i), depth+1, left)
		if !ok {
			return nil, false
		}
		if child == nil {
			return n, true
		}
		n.Items = append(n.Items, child)
	}
}

func choiceHas(list []segment.Choice, v string) bool {
	return slices.ContainsFunc(list, func(c segment.Choice) bool { return c.Value == v })
}

// parseSegForm reads the tree of a posted form.
func parseSegForm(form url.Values) (*segNode, bool) {
	left := maxFormNodes
	root, ok := readSegNode(form, segRoot, 1, &left)
	if !ok || root == nil || !root.IsGroup() {
		return nil, false
	}
	return root, true
}

// node turns the typed form into the stored shape, taking only the fields its
// type uses. Text that is not a number becomes a problem at its path (and reads
// as 1, so that the range of the same field is not reported as well).
func (n *segNode) node(path string, problems *segment.ValidationError) segment.Node {
	number := func(s, what string) int {
		if s == "" {
			return 0
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			*problems = append(*problems, segment.Problem{Path: path, Message: what + " must be a whole number"})
			return 1
		}
		return v
	}
	if n.IsGroup() {
		out := segment.Node{Match: n.Match}
		for i, item := range n.Items {
			out.Items = append(out.Items, item.node(path+"."+strconv.Itoa(i), problems))
		}
		return out
	}
	out := segment.Node{Type: n.Type}
	switch n.Type {
	case segment.TypeDid:
		out.Event, out.Times, out.Days = n.Event, number(n.Times, "times"), number(n.Days, "days")
	case segment.TypeNotDone:
		out.Event, out.Days = n.Event, number(n.Days, "days")
	case segment.TypeCredit:
		out.Op = n.Op
		if n.Number == "" {
			*problems = append(*problems, segment.Problem{Path: path, Message: "write a balance"})
		}
		out.Number = number(n.Number, "the balance")
	case segment.TypeRegistered:
		out.Op = n.Op
		if n.Op == segment.OpOnOrAfter || n.Op == segment.OpBefore {
			out.Value = n.Value
		} else {
			out.Number = number(n.Number, "days")
		}
	default:
		out.Op, out.Value = n.Op, n.Value
	}
	return out
}

// definition is the form as a checked definition, or everything wrong with it.
func (n *segNode) definition() (segment.Definition, segment.ValidationError) {
	var problems segment.ValidationError
	d := segment.New(n.node(segRoot, &problems))
	var more segment.ValidationError
	if errors.As(d.Validate(), &more) {
		problems = append(problems, more...)
	}
	return d, problems
}

// formNode is a stored node as the form shows it.
func formNode(n segment.Node) *segNode {
	num := func(v int) string {
		if v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	}
	if n.IsGroup() {
		out := &segNode{Type: segGroup, Match: n.Match}
		for _, item := range n.Items {
			out.Items = append(out.Items, formNode(item))
		}
		return out
	}
	out := &segNode{Type: n.Type, Op: n.Op, Value: n.Value, Number: num(n.Number), Event: n.Event, Times: num(n.Times), Days: num(n.Days)}
	if n.Type == segment.TypeCredit {
		out.Number = strconv.Itoa(n.Number) // a balance of 0 is meant
	}
	return out
}

// newSegNode is a condition with the values the form starts with; nil = no such type.
func newSegNode(typ string) *segNode {
	n := &segNode{Type: typ}
	switch typ {
	case segment.TypePlan:
		n.Op, n.Value = segment.OpIs, segment.PlanNone
	case segment.TypeCredit:
		n.Op, n.Number = segment.OpAtMost, "0"
	case segment.TypePlatform:
		n.Op, n.Value = segment.OpIs, "android"
	case segment.TypeAppVersion:
		n.Op = segment.OpBelow
	case segment.TypeLanguage:
		n.Op, n.Value = segment.OpIs, "vi"
	case segment.TypeRegistered:
		n.Op, n.Number = segment.OpWithinDays, "7"
	case segment.TypeDid:
		n.Event, n.Times, n.Days = "app_opened", "1", "7"
	case segment.TypeNotDone:
		n.Event, n.Days = "app_opened", "7"
	default:
		return nil
	}
	return n
}

// find returns the node at path and its parent.
func (n *segNode) find(path string) (node, parent *segNode, index int) {
	parts := strings.Split(path, ".")
	if parts[0] != segRoot {
		return nil, nil, 0
	}
	node = n
	for _, p := range parts[1:] {
		i, err := strconv.Atoi(p)
		if err != nil || i < 0 || i >= len(node.Items) {
			return nil, nil, 0
		}
		node, parent, index = node.Items[i], node, i
	}
	return node, parent, index
}

func (n *segNode) size() (conditions, groups int) {
	if !n.IsGroup() {
		return 1, 0
	}
	groups = 1
	for _, item := range n.Items {
		c, g := item.size()
		conditions, groups = conditions+c, groups+g
	}
	return conditions, groups
}

// change does the add / group / remove button do. It returns a message when the
// button can not do what it says.
func (n *segNode) change(do string, form url.Values) string {
	verb, path, _ := strings.Cut(do, ":")
	target, parent, index := n.find(path)
	if target == nil {
		return "That button no longer matches the form."
	}
	conditions, groups := n.size()
	switch {
	case verb == "remove" && parent != nil:
		parent.Items = slices.Delete(parent.Items, index, index+1)
	case verb == "add" && target.IsGroup():
		if conditions >= segment.MaxConditions {
			return "A segment has at most " + strconv.Itoa(segment.MaxConditions) + " conditions."
		}
		added := newSegNode(form.Get("n." + path + ".new"))
		if added == nil {
			return "Choose what kind of condition to add."
		}
		target.Items = append(target.Items, added)
	case verb == "group" && target.IsGroup():
		if groups >= segment.MaxGroups || strings.Count(path, ".")+2 > segment.MaxDepth {
			return "No more groups can be added here."
		}
		match := segment.MatchAny
		if target.Match == segment.MatchAny {
			match = segment.MatchAll
		}
		target.Items = append(target.Items, &segNode{Type: segGroup, Match: match})
	default:
		return "That button no longer matches the form."
	}
	return ""
}

func segOptions(list []segment.Choice, selected string) []option {
	out := make([]option, len(list))
	for i, c := range list {
		out[i] = option{Value: c.Value, Label: c.Label, Selected: c.Value == selected}
	}
	return out
}

// prepare fills in what the template needs.
func (n *segNode) prepare(path string, problems segment.ValidationError) {
	n.Path, n.Root, n.Errors = path, path == segRoot, nil
	for _, p := range problems {
		if p.Path == path {
			n.Errors = append(n.Errors, p.Message)
		}
	}
	if n.IsGroup() {
		n.Matches = choices(n.Match, [2]string{segment.MatchAll, "all of these (AND)"}, [2]string{segment.MatchAny, "any of these (OR)"})
		n.Ad = segOptions(segment.Types(), "")
		n.CanGroup = strings.Count(path, ".")+2 <= segment.MaxDepth
		for i, item := range n.Items {
			item.prepare(path+"."+strconv.Itoa(i), problems)
		}
		return
	}
	for _, t := range segment.Types() {
		if t.Value == n.Type {
			n.Label = t.Label
		}
	}
	n.Ops = segOptions(segment.Ops(n.Type), n.Op)
	n.Values = segOptions(segment.Values(n.Type), n.Value)
	if n.Type == segment.TypeDid || n.Type == segment.TypeNotDone {
		n.Events = stepOptions(n.Event, "")
		if !slices.Contains(journey.Steps(), n.Event) {
			n.Events = append([]option{{Label: "(choose)", Selected: true}}, n.Events...)
		}
	}
}
