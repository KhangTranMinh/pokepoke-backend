// Package form is what the forms of /admin share: the confirmation step, selects
// and the guard against sending one form twice.
package form

import (
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
)

// Field is a hidden input of a form.
type Field struct{ Name, Value string }

// Confirm is step one of any write: what will happen and the form doing it.
type Confirm struct {
	Key, Title, Action string
	Changes            []widget.Change
	Warning            string // "" = none
	Note               string
	Fields             []Field
}

// PostedIDs reads id and revision; both 0 = a new segment.
func PostedIDs(r *http.Request) (id, revision int64, ok bool) {
	var err1, err2 error
	id, err1 = strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	revision, err2 = strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return id, revision, err1 == nil && err2 == nil && id >= 0 && revision >= 0
}
