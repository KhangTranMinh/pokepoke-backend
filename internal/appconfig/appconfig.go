// Package appconfig is the app version gate (docs/api.md §12): the minimum and
// latest app version per platform, GET /v1/app-config, and the middleware that
// answers 426 update_required to builds below the minimum.
package appconfig

// Force update: phiên bản tối thiểu và mới nhất cho từng platform. File này là phần tính toán thuần;
// service.go giữ giá trị hiện hành, http.go là endpoint và middleware.

// Platforms of the apps.
const (
	Android = "android"
	IOS     = "ios"
)

// NoMinimum is the minimum version reported when none is configured.
const NoMinimum = "0.0.0"

// Settings is the configuration of one platform. Empty strings = not set.
type Settings struct {
	MinVersion    string // MAJOR.MINOR.PATCH (see Validate)
	LatestVersion string // MAJOR.MINOR.PATCH
	UpdateURL     string // https URL of the store page
}

// Policy is the version rules of both platforms. The zero value
// requires and announces nothing.
type Policy struct {
	Android, IOS Settings
}

// Info is the response of GET /v1/app-config.
type Info struct {
	Platform      string  `json:"platform"`
	MinVersion    string  `json:"minVersion"`
	LatestVersion *string `json:"latestVersion"`
	UpdateURL     *string `json:"updateUrl"`
}

func (p Policy) settings(platform string) (Settings, bool) {
	switch platform {
	case Android:
		return p.Android, true
	case IOS:
		return p.IOS, true
	}
	return Settings{}, false
}

// with returns a copy of p holding s for platform (unchanged if unknown).
func (p Policy) with(platform string, s Settings) Policy {
	switch platform {
	case Android:
		p.Android = s
	case IOS:
		p.IOS = s
	}
	return p
}

// Info returns the rules of platform; false for an unknown platform.
func (p Policy) Info(platform string) (Info, bool) {
	s, ok := p.settings(platform)
	if !ok {
		return Info{}, false
	}
	info := Info{Platform: platform, MinVersion: NoMinimum}
	if s.MinVersion != "" {
		info.MinVersion = s.MinVersion
	}
	if s.LatestVersion != "" {
		info.LatestVersion = &s.LatestVersion
	}
	if s.UpdateURL != "" {
		info.UpdateURL = &s.UpdateURL
	}
	return info, true
}

// Outdated reports whether version of platform is below the configured minimum.
// Anything that cannot be judged (unknown platform, unreadable version, no
// minimum) is not outdated.
func (p Policy) Outdated(platform, version string) bool {
	s, ok := p.settings(platform)
	if !ok {
		return false
	}
	floor, ok := ParseVersion(s.MinVersion)
	if !ok {
		return false
	}
	v, ok := ParseVersion(version)
	return ok && v.Compare(floor) < 0
}
