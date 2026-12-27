package journey

// Sơ đồ luồng: mỗi lượt dùng cho đúng một đường đi, bắt đầu (hoặc kết thúc, chiều ngược) ở lần đầu gặp bước
// đã chọn.

import (
	"cmp"
	"slices"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Limits of the diagram.
const (
	FlowColumns  = 5 // the chosen step and four more
	FlowBranches = 5 // per column, the rest is "Other"
)

// NodeKind tells the steps of a column from its two special boxes.
type NodeKind int

// Kinds of a node.
const (
	NodeStep  NodeKind = iota
	NodeOther          // every step below the top FlowBranches of the column
	NodeEnd            // the visit has nothing further: it left the app (or, reversed, started here)
)

// Node is one box of a column.
type Node struct {
	Kind  NodeKind
	Step  string // "" unless NodeStep
	Count int    // visits
}

// Link is the visits going from a node of column Column to a node of the next
// one (by index in their columns).
type Link struct {
	Column, From, To, Count int
}

// Flow is the diagram. Column 0 is the chosen step; further columns follow it
// forward in time, or backward when Reverse.
type Flow struct {
	Anchor  string
	Reverse bool
	Visits  int // visits that contain the anchor
	Columns [][]Node
	Links   []Link
}

// visitKey is one visit: a usage session of one installation.
type visitKey struct{ session, installation string }

// sortEvents puts events in the order they happened: time, then the client's
// sequence number.
func sortEvents(evs []db.JourneyEvent) {
	slices.Reverse(evs) // the query returns newest first
	slices.SortStableFunc(evs, func(a, b db.JourneyEvent) int {
		return cmp.Or(cmp.Compare(a.OccurredAt, b.OccurredAt), cmp.Compare(a.Seq, b.Seq))
	})
}

// buildFlow analyses events already sorted by sortEvents. platform "" = any.
func buildFlow(evs []db.JourneyEvent, anchor string, reverse bool, platform string) *Flow {
	type visit struct {
		steps    []string // consecutive repeats merged
		platform string
		at       int // index of the anchor in steps, -1 = not there
	}
	visits := map[visitKey]*visit{}
	var order []*visit
	for _, e := range evs {
		if e.SessionID == "" || e.InstallationID == "" {
			continue // a server event outside any visit
		}
		k := visitKey{e.SessionID, e.InstallationID}
		v := visits[k]
		if v == nil {
			v = &visit{at: -1}
			visits[k] = v
			order = append(order, v)
		}
		if e.Platform != "" {
			v.platform = e.Platform
		}
		step := stepOf(e.Name, e.Detail)
		if n := len(v.steps); n == 0 || v.steps[n-1] != step {
			v.steps = append(v.steps, step)
		}
		// Also on a merged repeat: the anchor may name a kind of payment.
		if v.at < 0 && matches(anchor, e.Name, e.Detail) {
			v.at = len(v.steps) - 1
		}
	}

	var paths [][]string
	for _, v := range order {
		if v.at < 0 || (platform != "" && v.platform != platform) {
			continue
		}
		var path []string
		for i := v.at; i >= 0 && i < len(v.steps) && len(path) < FlowColumns; {
			path = append(path, v.steps[i])
			if reverse {
				i--
			} else {
				i++
			}
		}
		path[0] = anchor
		paths = append(paths, path)
	}
	return layoutFlow(paths, anchor, reverse)
}

// layoutFlow counts the paths into columns. A path shorter than FlowColumns
// ends in the end box of the next column.
func layoutFlow(paths [][]string, anchor string, reverse bool) *Flow {
	f := &Flow{Anchor: anchor, Reverse: reverse, Visits: len(paths)}
	if len(paths) == 0 {
		return f
	}
	at := make([]int, len(paths)) // node of each path in the previous column
	for col := range FlowColumns {
		counts := map[string]int{}
		ended := 0
		for _, p := range paths {
			switch {
			case col < len(p):
				counts[p[col]]++
			case col == len(p):
				ended++
			}
		}
		if len(counts) == 0 && ended == 0 {
			break
		}
		top := make([]Node, 0, len(counts))
		for s, n := range counts {
			top = append(top, Node{Step: s, Count: n})
		}
		slices.SortFunc(top, func(a, b Node) int { return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Step, b.Step)) })
		other := 0
		if len(top) > FlowBranches {
			for _, n := range top[FlowBranches:] {
				other += n.Count
			}
			top = top[:FlowBranches]
		}
		index := map[string]int{}
		for i, n := range top {
			index[n.Step] = i
		}
		otherAt, endAt := -1, -1
		if other > 0 {
			otherAt = len(top)
			top = append(top, Node{Kind: NodeOther, Count: other})
		}
		if ended > 0 {
			endAt = len(top)
			top = append(top, Node{Kind: NodeEnd, Count: ended})
		}
		f.Columns = append(f.Columns, top)

		links := map[[2]int]int{}
		for i, p := range paths {
			var to int
			switch {
			case col < len(p):
				var ok bool
				if to, ok = index[p[col]]; !ok {
					to = otherAt
				}
			case col == len(p):
				to = endAt
			default:
				continue
			}
			if col > 0 {
				links[[2]int{at[i], to}]++
			}
			at[i] = to
		}
		for k, n := range links {
			f.Links = append(f.Links, Link{Column: col - 1, From: k[0], To: k[1], Count: n})
		}
	}
	slices.SortFunc(f.Links, func(a, b Link) int {
		return cmp.Or(cmp.Compare(a.Column, b.Column), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return f
}
