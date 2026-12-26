package server

import (
	"html"
	"regexp"
	"strings"
	"testing"
)

var (
	// OwnScript is the one script tag of the dashboard.
	OwnScript = regexp.MustCompile(`<script src="/admin/static/admin\.js\?v=abc1234" defer></script>`)
	// InlineCode is what the Content-Security-Policy refuses anyway.
	// InlineCode finds handlers written in the page.
	InlineCode = regexp.MustCompile(`<[^>]+\s(on[a-z]+)=|javascript:`)
	// DialogLink finds the links that open a dialog.
	DialogLink = regexp.MustCompile(`<a[^>]* href="([^"]+)"[^>]* data-dialog>`)
	// SideLink finds the entries of the menu.
	SideLink = regexp.MustCompile(`<li><a href="([^"]+)"( class="active" aria-current="page")?>([^<]+)</a></li>`)
)

// ForeignScript reports any script or inline code that is not the dashboard's own.
func ForeignScript(body string) bool {
	return strings.Contains(OwnScript.ReplaceAllString(body, ""), "<script") || InlineCode.MatchString(body)
}

// WantCSP is the policy of a page without images.
const WantCSP = "default-src 'self'; style-src 'self' 'unsafe-inline'"

const (
	// OwnImages allows the artwork of this server.
	OwnImages = "img-src 'self' " + BaseURL
	// TCGdexImages also allows the pictures of TCGdex.
	TCGdexImages = "img-src 'self' https://assets.tcgdex.net " + BaseURL
)

// MustContain fails the test for every missing text.
func MustContain(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("page does not contain %q", w)
		}
	}
}

// WrongInput finds the wrong names of a quiz form.
var WrongInput = regexp.MustCompile(`name="wrong[123]" value="([a-z-]+)"`)

var tags = regexp.MustCompile(`<[^>]*>`)

// Text is what a reader sees of body: no tags, entities decoded, runs of white
// space as one space. A list item or a table cell ends a word.
func Text(body string) string {
	body = strings.NewReplacer("</li>", " ", "</dd>", "; ", "</dt>", ": ", "</td>", " ").Replace(body)
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(body, ""))), " ")
}
