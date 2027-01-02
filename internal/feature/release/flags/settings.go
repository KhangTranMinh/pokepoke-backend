package flags

// Giá trị của một cờ: đọc từ form và kiểm.

import (
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Settings are the values of one flag.
type Settings = db.FlagValues

// ValidationError holds one message per rejected field.
type ValidationError map[string]string

func (e ValidationError) Error() string {
	parts := make([]string, 0, len(e))
	for _, f := range []string{FieldMinAndroid, FieldMinIOS, FieldPercent} {
		if m, ok := e[f]; ok {
			parts = append(parts, f+": "+m)
		}
	}
	return "invalid feature flag: " + strings.Join(parts, "; ")
}

// Parse builds Settings from form values; the error is a ValidationError. An
// empty minimum version means any (0.0.0).
func Parse(enabled, android, ios bool, minAndroid, minIOS, percent string) (Settings, error) {
	s := Settings{Enabled: enabled, Android: android, IOS: ios, MinAndroid: minAndroid, MinIOS: minIOS}
	if s.MinAndroid == "" {
		s.MinAndroid = appconfig.NoMinimum
	}
	if s.MinIOS == "" {
		s.MinIOS = appconfig.NoMinimum
	}
	n, err := strconv.Atoi(percent)
	if err != nil {
		n = -1
	}
	s.Percent = n
	return s, Validate(s)
}

// Validate checks settings before they are stored.
func Validate(s Settings) error {
	errs := ValidationError{}
	for field, raw := range map[string]string{FieldMinAndroid: s.MinAndroid, FieldMinIOS: s.MinIOS} {
		// Only the plain triple: a suffix would be ignored when comparing.
		if v, ok := appconfig.ParseVersion(raw); !ok || v.String() != raw {
			errs[field] = "must be MAJOR.MINOR.PATCH, e.g. 1.6.0, or empty for any version"
		}
	}
	if s.Percent < 0 || s.Percent > 100 {
		errs[FieldPercent] = "must be a whole number from 0 to 100"
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}
