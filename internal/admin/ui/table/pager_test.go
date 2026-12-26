package table

import (
	"net/url"
	"testing"
)

func TestNewPager(t *testing.T) {
	q := url.Values{"flavor": {"dev"}}
	tests := []struct {
		name       string
		page       int
		total      int64
		wantPages  int
		prev, next string
	}{
		{"empty", 1, 0, 1, "", ""},
		{"exactly one page", 1, PageSize, 1, "", ""},
		{"first of two", 1, PageSize + 1, 2, "", "/admin/x?flavor=dev&page=2"},
		{"last of two", 2, PageSize + 1, 2, "/admin/x?flavor=dev", ""},
		{"middle", 2, 3 * PageSize, 3, "/admin/x?flavor=dev", "/admin/x?flavor=dev&page=3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewPager("/admin/x", q, tt.page, tt.total)
			if p.Pages != tt.wantPages || p.PrevURL != tt.prev || p.NextURL != tt.next {
				t.Fatalf("pager = %+v", p)
			}
		})
	}
}
