package admin

// Biểu đồ cột vẽ bằng CSS, chiều cao tính sẵn theo phần trăm ở server.

// chartBar is one column of the CSS bar chart (templates/chart.html).
type chartBar struct {
	Title  string // tooltip with the exact numbers
	Label  string // axis label, "" for none
	Pct    int    // height, percent of the tallest column
	BadPct int    // share of this column drawn as failures, percent
}

// percentOf is n as a percentage of total, at least 1 for a non-zero n so that
// a small value stays visible.
func percentOf(n, total int64) int {
	if n <= 0 || total <= 0 {
		return 0
	}
	return max(1, int(n*100/total))
}
