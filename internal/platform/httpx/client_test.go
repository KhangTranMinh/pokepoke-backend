package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInstallationAndSessionID_InvalidValuesAreIgnored(t *testing.T) {
	const id = "0190d0f2-1111-7222-8333-944444444444"
	for name, tc := range map[string]struct{ in, want string }{
		"valid":      {id, id},
		"upper case": {"0190D0F2-1111-7222-8333-944444444444", id},
		"missing":    {"", ""},
		"garbage":    {"not-a-uuid", ""},
		"urn form":   {"urn:uuid:" + id, ""},
		"too long":   {id + "0", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.in != "" {
			r.Header.Set(HeaderInstallationID, tc.in)
			r.Header.Set(HeaderSessionID, tc.in)
		}
		if got := InstallationID(r); got != tc.want {
			t.Errorf("%s: InstallationID = %q, want %q", name, got, tc.want)
		}
		if got := SessionID(r); got != tc.want {
			t.Errorf("%s: SessionID = %q, want %q", name, got, tc.want)
		}
	}
}
