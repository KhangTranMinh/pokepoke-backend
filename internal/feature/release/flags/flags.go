// Package flags switches features on and off (docs/api.md §13): the flag keys
// declared in code, the evaluation for one caller, GET /v1/features and the
// Require middleware that answers 403 feature_disabled.
package flags

// Phần tính toán thuần: một cờ + một người gọi -> bật hay tắt. service.go giữ cờ trong RAM, http.go là endpoint
// và middleware. Giống Firebase Remote Config tối giản, tự làm.

import (
	"crypto/sha256"
	"encoding/binary"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
)

// Subject is the caller a flag is evaluated for. Every field may be empty.
type Subject struct {
	UserID         string // of a valid access token
	InstallationID string // X-Installation-Id
	Platform       string // X-App-Platform
	Version        string // X-App-Version
}

// evaluate applies api.md §13.2, in its order. listed tells whether the user is
// on the flag's individual list.
func evaluate(key string, v Settings, listed bool, s Subject) bool {
	// 1. master switch.
	if !v.Enabled {
		return false
	}
	// 2. platform and app version; both headers are required.
	var minVersion string
	switch s.Platform {
	case appconfig.Android:
		if !v.Android {
			return false
		}
		minVersion = v.MinAndroid
	case appconfig.IOS:
		if !v.IOS {
			return false
		}
		minVersion = v.MinIOS
	default:
		return false
	}
	have, ok := appconfig.ParseVersion(s.Version)
	if !ok {
		return false
	}
	// An unreadable stored minimum closes the flag rather than opening it.
	floor, ok := appconfig.ParseVersion(minVersion)
	if !ok || have.Compare(floor) < 0 {
		return false
	}
	// 3. individually enabled users.
	if listed {
		return true
	}
	// 4. percentage rollout.
	id := s.UserID
	if id == "" {
		id = s.InstallationID
	}
	if id == "" {
		return v.Percent >= 100
	}
	return bucket(key, id) < v.Percent
}

// bucket places id in 0..99 for key. It never changes, so raising the
// percentage only adds callers.
//
// Băm "<key>:<id>" nên cùng một người có vị trí khác nhau ở mỗi cờ: không phải lúc nào cũng cùng một nhóm
// được thử tính năng mới.
func bucket(key, id string) int {
	sum := sha256.Sum256([]byte(key + ":" + id))
	return int(binary.BigEndian.Uint32(sum[:4]) % 100)
}
