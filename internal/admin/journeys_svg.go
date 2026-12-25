package admin

// Toạ độ của sơ đồ luồng, tính sẵn ở server; template chỉ vẽ SVG. Chiều ngược: cột của bước đã chọn nằm bên
// phải cùng, nên hình vẫn đọc từ trái sang phải theo thời gian.

import (
	"fmt"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
)

// Geometry of the diagram, in SVG units.
const (
	flowColumnStep = 220 // from a column to the next
	flowNodeWidth  = 12
	flowBarsHeight = 340 // all visits of a column together
	flowGap        = 26  // between nodes: room for a label
	flowTop        = 28  // room for the column headings
	flowLabelRoom  = 200 // right of the last column
)

type svgNode struct {
	X, Y, H, TextX, TextY int
	Class, Label, Title   string
}

type svgLink struct {
	D, Class, Title string
	Width           int
}

type svgHead struct {
	X    int
	Text string
}

// flowRow is a line of the table that says what the diagram says.
type flowRow struct {
	Step, From, To string
	Visits, Share  int
}

type flowDiagram struct {
	Width, Height int
	Summary       string
	Heads         []svgHead
	Nodes         []svgNode
	Links         []svgLink
	Table         []flowRow
}

func nodeLabel(n journey.Node, reverse bool) string {
	switch {
	case n.Kind == journey.NodeOther:
		return "Other"
	case n.Kind == journey.NodeEnd && reverse:
		return "Visit started"
	case n.Kind == journey.NodeEnd:
		return "Left the app"
	}
	return journey.Label(n.Step)
}

func columnName(column int, reverse bool) string {
	switch {
	case column == 0:
		return "Chosen step"
	case reverse:
		return strconv.Itoa(column) + " before"
	}
	return strconv.Itoa(column) + " after"
}

func drawFlow(f *journey.Flow) flowDiagram {
	var d flowDiagram
	if f == nil || f.Visits == 0 {
		return d
	}
	cols := len(f.Columns)
	x := func(col int) int {
		if f.Reverse {
			col = cols - 1 - col
		}
		return col * flowColumnStep
	}
	height := func(n int) int { return max(2, n*flowBarsHeight/f.Visits) }

	type placed struct{ y, out, in int } // out / in: height already used by links
	at := make([][]placed, cols)
	for c, column := range f.Columns {
		y := flowTop
		at[c] = make([]placed, len(column))
		d.Heads = append(d.Heads, svgHead{X: x(c), Text: columnName(c, f.Reverse)})
		for i, n := range column {
			h := height(n.Count)
			at[c][i].y = y
			class := "node"
			switch n.Kind {
			case journey.NodeOther:
				class = "node other"
			case journey.NodeEnd:
				class = "node end"
			}
			label := nodeLabel(n, f.Reverse)
			d.Nodes = append(d.Nodes, svgNode{
				X: x(c), Y: y, H: h, TextX: x(c) + flowNodeWidth + 5, TextY: y + h/2 + 4, Class: class,
				Label: label + " · " + strconv.Itoa(n.Count),
				Title: fmt.Sprintf("%s, %s: %d visits", columnName(c, f.Reverse), label, n.Count),
			})
			y += h + flowGap
		}
		d.Height = max(d.Height, y)
	}
	for _, l := range f.Links {
		// The earlier side of a link is drawn on the left.
		leftCol, left, rightCol, right := l.Column, l.From, l.Column+1, l.To
		if f.Reverse {
			leftCol, left, rightCol, right = rightCol, right, leftCol, left
		}
		width := max(1, l.Count*flowBarsHeight/f.Visits)
		a, b := &at[leftCol][left], &at[rightCol][right]
		x1, x2 := x(leftCol)+flowNodeWidth, x(rightCol)
		y1, y2 := a.y+a.out+width/2, b.y+b.in+width/2
		a.out += width
		b.in += width
		mid := (x1 + x2) / 2
		from, to := nodeLabel(f.Columns[leftCol][left], f.Reverse), nodeLabel(f.Columns[rightCol][right], f.Reverse)
		class := "link"
		if f.Columns[l.Column+1][l.To].Kind == journey.NodeEnd {
			class = "link end"
		}
		d.Links = append(d.Links, svgLink{
			D: fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2), Class: class, Width: width,
			Title: fmt.Sprintf("%s → %s: %d visits", from, to, l.Count),
		})
		d.Table = append(d.Table, flowRow{
			Step: columnName(l.Column+1, f.Reverse), From: from, To: to, Visits: l.Count, Share: (l.Count*100 + f.Visits/2) / f.Visits,
		})
	}
	d.Width = (cols-1)*flowColumnStep + flowLabelRoom
	d.Summary = fmt.Sprintf("Flow of %d visits containing %s; the table below has the same numbers.", f.Visits, journey.Label(f.Anchor))
	return d
}
