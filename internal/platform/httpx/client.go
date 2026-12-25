package httpx

// Hai header định danh app gửi kèm request (api.md, đầu file). Đọc ở đúng một chỗ này: thiếu hoặc sai định
// dạng thì coi như không có, không bao giờ báo lỗi.

import (
	"net/http"
	"regexp"
	"strings"
)

// Request headers identifying an installation and a usage session.
const (
	HeaderInstallationID = "X-Installation-Id"
	HeaderSessionID      = "X-Session-Id"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// InstallationID returns the X-Installation-Id of r in lower case, or "" when
// it is missing or not a UUID.
func InstallationID(r *http.Request) string { return uuidHeader(r, HeaderInstallationID) }

// SessionID returns the X-Session-Id of r in lower case, or "" when it is
// missing or not a UUID.
func SessionID(r *http.Request) string { return uuidHeader(r, HeaderSessionID) }

func uuidHeader(r *http.Request, name string) string {
	v := r.Header.Get(name)
	if !uuidPattern.MatchString(v) {
		return ""
	}
	return strings.ToLower(v)
}
