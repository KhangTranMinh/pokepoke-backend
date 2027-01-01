package heartbeat

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	maxVersionLen = 32
	maxModelLen   = 64
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Report is the decoded request body. Pointers tell "missing" from zero values.
type Report struct {
	InstallationID *string `json:"installationId"`
	Platform       *string `json:"platform"`
	Flavor         *string `json:"flavor"`
	AppVersion     *string `json:"appVersion"`
	BuildNumber    *int64  `json:"buildNumber"`
	OSVersion      *string `json:"osVersion"`
	DeviceModel    *string `json:"deviceModel"`
	Locale         *string `json:"locale"`
	PushEnabled    *bool   `json:"pushEnabled"`
}

// Validate checks the report against api.md §11.1. It returns the installation
// to store (without UserID) and the names of the invalid fields.
//
// Gom mọi trường sai vào `bad` rồi trả một lần, app dev thấy hết lỗi trong một response.
// str và oneOf là hàm cục bộ (lambda) dùng chung biến bad.
func (r Report) Validate() (db.Installation, []string) {
	var bad []string
	str := func(name string, v *string, maxLen int) string {
		if v == nil || strings.TrimSpace(*v) == "" || utf8.RuneCountInString(*v) > maxLen {
			bad = append(bad, name)
			return ""
		}
		return strings.TrimSpace(*v)
	}
	oneOf := func(name string, v *string, allowed ...string) string {
		if v != nil {
			for _, a := range allowed {
				if *v == a {
					return a
				}
			}
		}
		bad = append(bad, name)
		return ""
	}

	var in db.Installation
	if r.InstallationID == nil || !uuidRe.MatchString(*r.InstallationID) {
		bad = append(bad, "installationId")
	} else {
		in.ID = strings.ToLower(*r.InstallationID)
	}
	in.Platform = oneOf("platform", r.Platform, "android", "ios")
	switch in.Platform {
	case "ios":
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "prod")
	case "android":
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "stg", "prod")
	default:
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "stg", "prod") // platform already reported invalid
	}
	in.AppVersion = str("appVersion", r.AppVersion, maxVersionLen)
	if r.BuildNumber == nil || *r.BuildNumber < 0 {
		bad = append(bad, "buildNumber")
	} else {
		in.BuildNumber = *r.BuildNumber
	}
	in.OSVersion = str("osVersion", r.OSVersion, maxVersionLen)
	in.DeviceModel = str("deviceModel", r.DeviceModel, maxModelLen)
	in.Locale = oneOf("locale", r.Locale, "en", "vi")
	if r.PushEnabled == nil {
		bad = append(bad, "pushEnabled")
	} else {
		in.PushEnabled = *r.PushEnabled
	}
	return in, bad
}
