package httpx

// Phân trang bằng cursor, dùng chung cho mọi danh sách của Phase 3 (api.md §14.2). Cursor là id của dòng cuối
// trang trước, mã hóa base64 để app không dựa vào nội dung của nó.

import (
	"encoding/base64"
	"net/http"
	"strconv"
)

// Page size limits of cursor lists.
const (
	DefaultPageLimit = 20
	MaxPageLimit     = 50
)

// Cursor is the opaque nextCursor continuing after the row id.
func Cursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

// PageParams reads ?cursor=&limit= of r: the id to continue from (0 = first
// page) and the page size. A bad value writes 400 invalid_parameter and
// returns false.
func PageParams(w http.ResponseWriter, r *http.Request) (before int64, limit int, ok bool) {
	q := r.URL.Query()
	limit = DefaultPageLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxPageLimit {
			WriteError(w, r, http.StatusBadRequest, CodeInvalidParameter, "limit must be from 1 to 50")
			return 0, 0, false
		}
		limit = n
	}
	if raw := q.Get("cursor"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err == nil {
			before, err = strconv.ParseInt(string(b), 10, 64)
		}
		if err != nil || before < 1 {
			WriteError(w, r, http.StatusBadRequest, CodeInvalidParameter, "cursor is not valid")
			return 0, 0, false
		}
	}
	return before, limit, true
}
