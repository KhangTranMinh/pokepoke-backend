package traffic

// Đếm và ước lượng độ trễ của một nhóm request.

import (
	"fmt"
)

// bounds are the upper bounds (ms) of the latency histogram; one more bucket
// holds everything slower.
var bounds = [...]int{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

// Latency is a percentile estimate: the upper bound of the histogram bucket it
// falls in.
type Latency struct {
	Millis int
	Over   bool // slower than the largest bound (Millis)
	Valid  bool // false = no request
}

func (l Latency) String() string {
	switch {
	case !l.Valid:
		return "-"
	case l.Over:
		return fmt.Sprintf("> %d ms", l.Millis)
	}
	return fmt.Sprintf("≤ %d ms", l.Millis)
}

type counts struct {
	n, c4, c5 int64
	hist      [len(bounds) + 1]int64
}

func (c *counts) add(o *counts) {
	c.n += o.n
	c.c4 += o.c4
	c.c5 += o.c5
	for i := range c.hist {
		c.hist[i] += o.hist[i]
	}
}

// percentile returns the bucket holding the p-th percentile (nearest rank).
func (c *counts) percentile(p int64) Latency {
	if c.n == 0 {
		return Latency{}
	}
	rank := (c.n*p + 99) / 100
	var seen int64
	for i, b := range bounds {
		if seen += c.hist[i]; seen >= rank {
			return Latency{Millis: b, Valid: true}
		}
	}
	return Latency{Millis: bounds[len(bounds)-1], Over: true, Valid: true}
}
