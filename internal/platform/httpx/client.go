package httpx

// Hai header định danh app gửi kèm request (api.md, đầu file). Đọc ở đúng một chỗ này: thiếu hoặc sai định
// dạng thì coi như không có, không bao giờ báo lỗi.

import (
	"context"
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

// Client is who sent a request, as far as its headers say.
type Client struct {
	InstallationID, SessionID string // "" = not sent
}

// ClientOf reads both identifying headers of r.
func ClientOf(r *http.Request) Client {
	return Client{InstallationID: InstallationID(r), SessionID: SessionID(r)}
}

type clientKey struct{}

// WithClient returns ctx carrying c, for code below the handler that records
// which app did something.
func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

// ClientFrom returns the Client set by WithClient, or the zero Client.
func ClientFrom(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}

// ParseUUID returns v in lower case when it is a UUID in its 36 character form.
func ParseUUID(v string) (string, bool) {
	if !uuidPattern.MatchString(v) {
		return "", false
	}
	return strings.ToLower(v), true
}

// InstallationID returns the X-Installation-Id of r in lower case, or "" when
// it is missing or not a UUID.
func InstallationID(r *http.Request) string { return uuidHeader(r, HeaderInstallationID) }

// SessionID returns the X-Session-Id of r in lower case, or "" when it is
// missing or not a UUID.
func SessionID(r *http.Request) string { return uuidHeader(r, HeaderSessionID) }

func uuidHeader(r *http.Request, name string) string {
	v, _ := ParseUUID(r.Header.Get(name))
	return v
}
