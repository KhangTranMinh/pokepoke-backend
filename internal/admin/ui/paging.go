package ui

import (
	"net/http"
	"net/url"
	"strconv"
)

// PageSize is the number of rows per table page.
const PageSize = 50

// Pager is the data of the simple Prev / Next links under a table.
type Pager struct {
	Page, Pages int
	Total       int64
	PrevURL     string // "" = no previous page
	NextURL     string
}

// PageParam reads ?page= (1-based, default 1).
func PageParam(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// NewPager counts the pages of total rows and links the neighbours of page under path, keeping q.
func NewPager(path string, q url.Values, page int, total int64) Pager {
	pages := max(1, int((total+PageSize-1)/PageSize))
	link := func(p int) string {
		v := url.Values{}
		for k, vals := range q {
			v[k] = vals
		}
		if p > 1 {
			v.Set("page", strconv.Itoa(p))
		} else {
			v.Del("page")
		}
		if enc := v.Encode(); enc != "" {
			return path + "?" + enc
		}
		return path
	}
	pg := Pager{Page: page, Pages: pages, Total: total}
	if page > 1 {
		pg.PrevURL = link(page - 1)
	}
	if page < pages {
		pg.NextURL = link(page + 1)
	}
	return pg
}

// OneOf returns v when it is one of allowed, else "".
func OneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}
