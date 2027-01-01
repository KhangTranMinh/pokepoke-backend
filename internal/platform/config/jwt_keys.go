package config

// Đọc JWT_SIGNING_KEYS.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// JWTKey is one signing key of JWT_SIGNING_KEYS.
//
// Cho phép nhiều khóa để xoay khóa mà không ai bị đăng xuất: khóa đầu dùng để ký token mới,
// các khóa còn lại vẫn kiểm được token cũ cho tới khi chúng hết hạn.
type JWTKey struct {
	ID     string
	Secret []byte
}

// Limits of the access token settings (docs/design.md §10).
const (
	minJWTKeyBytes    = 32
	defaultAccessTTL  = 15 * time.Minute
	minAccessTokenTTL = time.Minute
	maxAccessTokenTTL = time.Hour
)

var jwtKeyID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// parseJWTKeys parses `kid:base64,...`. Errors name an entry only by its
// position: whatever is in it may be key material.
func parseJWTKeys(raw string) ([]JWTKey, error) {
	var (
		out  []JWTKey
		errs []error
		seen = map[string]bool{}
		n    int
	)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n++
		kid, enc, ok := strings.Cut(part, ":")
		kid = strings.TrimSpace(kid)
		if !ok || !jwtKeyID.MatchString(kid) {
			errs = append(errs, fmt.Errorf("entry %d: expected kid:base64 with a kid of 1-32 characters [A-Za-z0-9_-]", n))
			continue
		}
		if seen[kid] {
			errs = append(errs, fmt.Errorf("entry %d: its kid is already used by an earlier entry", n))
			continue
		}
		seen[kid] = true
		secret, ok := decodeBase64(strings.TrimSpace(enc))
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("entry %d: the key is not valid base64", n))
		case len(secret) < minJWTKeyBytes:
			errs = append(errs, fmt.Errorf("entry %d: the key has %d bytes, at least %d are required", n, len(secret), minJWTKeyBytes))
		default:
			out = append(out, JWTKey{ID: kid, Secret: secret})
		}
	}
	if n == 0 {
		errs = append(errs, errors.New("no key listed"))
	}
	return out, errors.Join(errs...)
}

// decodeBase64 accepts the standard and URL alphabets, padded or not.
func decodeBase64(s string) ([]byte, bool) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, true
		}
	}
	return nil, false
}
