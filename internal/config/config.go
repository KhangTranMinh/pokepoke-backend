// Package config loads and validates the process configuration from
// environment variables (docs/plan.md §10).
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/appconfig"
)

// Environment names accepted by ENV.
const (
	EnvLocal = "local"
	EnvDev   = "dev"
	EnvQA    = "qa"
	EnvProd  = "prod"
)

// Config is the validated configuration. Fields are added as later tasks need them.
type Config struct {
	Env    string // ENV: local | dev | qa | prod
	Addr   string // ADDR: listen address, e.g. 127.0.0.1:8081
	DBPath string // DB_PATH: SQLite file, e.g. /var/lib/pokepoke/dev/pokepoke.db

	// PokeAPIBaseURL is POKEAPI_BASE_URL (optional, default DefaultPokeAPIBaseURL).
	PokeAPIBaseURL string

	// PublicImageBaseURL is PUBLIC_IMAGE_BASE_URL (required, no trailing slash):
	// every image URL in responses starts with it (plan.md §5.3).
	PublicImageBaseURL string

	// ImageDir is IMAGE_DIR (optional): where artwork / thumbnails are cached.
	// Empty disables the image cache job (every image URL stays the placeholder).
	ImageDir string

	// ServeImages is SERVE_IMAGES (optional, default false): serve ImageDir at
	// /images from this process (local development; Caddy does it on the VPS).
	ServeImages bool

	// GoogleClientIDs is GOOGLE_CLIENT_IDS (optional, comma-separated Web
	// client IDs of this environment's Google Cloud project). Empty disables
	// Google sign-in (POST /v1/auth/google answers 503).
	GoogleClientIDs []string

	// TrustedProxy is TRUSTED_PROXY (optional, default false): trust
	// X-Forwarded-For from a loopback peer (Caddy) for the client IP.
	TrustedProxy bool

	// SyncEnabled is SYNC_ENABLED (optional, default true): run the catalog sync job.
	SyncEnabled bool

	// FCMProjectID is FCM_PROJECT_ID: Firebase project the push is sent to
	// (required when PushTopics is not empty).
	FCMProjectID string

	// FCMCredentialsFile is FCM_CREDENTIALS_FILE (optional): service account
	// key. Empty = $CREDENTIALS_DIRECTORY/fcm.json (systemd LoadCredential).
	FCMCredentialsFile string

	// PublicBaseURL is PUBLIC_BASE_URL (optional): the public origin of this
	// environment, used by the /admin dashboard (Origin check, Secure cookie).
	// Empty = the origin (scheme://host) of PUBLIC_IMAGE_BASE_URL.
	PublicBaseURL string

	// AdminUsername is ADMIN_USERNAME (optional, default "admin").
	AdminUsername string

	// AdminPasswordHash is ADMIN_PASSWORD_HASH: a bcrypt hash of the dashboard
	// password. Empty disables the /admin dashboard. A secret.
	AdminPasswordHash string

	// BackupStatusFile is BACKUP_STATUS_FILE (optional): the status file the
	// backup script writes, shown by /admin. Empty = no backup information.
	BackupStatusFile string

	// PushTopics is PUSH_TOPICS (`topic=interval,...`). Empty = push disabled.
	PushTopics []PushTopic

	// JWTKeys is JWT_SIGNING_KEYS (required, `kid:base64,...`): the HMAC keys of
	// access tokens, the first one signs. Secrets.
	JWTKeys []JWTKey

	// AccessTokenTTL is ACCESS_TOKEN_TTL (optional, default 15m, 1m..60m).
	AccessTokenTTL time.Duration

	// Apps is the app version gate: APP_MIN_VERSION_*, APP_LATEST_VERSION_*
	// and APP_UPDATE_URL_* of ANDROID and IOS (all optional).
	Apps appconfig.Policy
}

// JWTKey is one signing key of JWT_SIGNING_KEYS.
type JWTKey struct {
	ID     string
	Secret []byte
}

// Limits of the access token settings (docs/plan.md §10).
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

// PushTopic is one FCM topic with its send interval.
type PushTopic struct {
	Name     string
	Interval time.Duration // >= 1 minute, divides 24 hours
}

// topicName is the FCM topic charset (docs/plan.md §10).
var topicName = regexp.MustCompile(`^[a-zA-Z0-9\-_.~%]+$`)

// parsePushTopics parses `topic=interval,...` (docs/plan.md §10). Every
// problem is returned together.
func parsePushTopics(raw string) ([]PushTopic, error) {
	var (
		out  []PushTopic
		errs []error
		seen = map[string]bool{}
	)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, dur, ok := strings.Cut(part, "=")
		name, dur = strings.TrimSpace(name), strings.TrimSpace(dur)
		if !ok {
			errs = append(errs, fmt.Errorf("%q: expected topic=interval (e.g. random-pokemon-dev=6h)", part))
			continue
		}
		if !topicName.MatchString(name) {
			errs = append(errs, fmt.Errorf("topic %q: only letters, digits and - _ . ~ %% are allowed", name))
			continue
		}
		if seen[name] {
			errs = append(errs, fmt.Errorf("topic %q is listed twice", name))
			continue
		}
		seen[name] = true
		d, err := time.ParseDuration(dur)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("topic %q: interval %q is not a duration (e.g. 5m, 6h)", name, dur))
		case d < time.Minute:
			errs = append(errs, fmt.Errorf("topic %q: interval %s is below 1m", name, d))
		case (24*time.Hour)%d != 0:
			errs = append(errs, fmt.Errorf("topic %q: interval %s does not divide 24h", name, d))
		default:
			out = append(out, PushTopic{Name: name, Interval: d})
		}
	}
	return out, errors.Join(errs...)
}

// DefaultPokeAPIBaseURL is the production PokeAPI (plan.md §10 lists the same
// value for every environment), so VPS env files need not set it.
const DefaultPokeAPIBaseURL = "https://pokeapi.co/api/v2/"

// Load reads the configuration through getenv (usually os.Getenv). Every
// problem is collected, so one run reports all missing or invalid variables.
func Load(getenv func(string) string) (Config, error) {
	var (
		cfg   Config
		errs  []error
		get   = func(k string) string { return strings.TrimSpace(getenv(k)) }
		fail  = func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
		valid = map[string]bool{EnvLocal: true, EnvDev: true, EnvQA: true, EnvProd: true}
	)

	switch v := get("ENV"); {
	case v == "":
		fail("ENV is required (one of local, dev, qa, prod)")
	case !valid[v]:
		fail("ENV=%q is invalid (one of local, dev, qa, prod)", v)
	default:
		cfg.Env = v
	}

	if v := get("ADDR"); v == "" {
		fail("ADDR is required (listen address, e.g. 127.0.0.1:8081)")
	} else if _, _, err := net.SplitHostPort(v); err != nil {
		fail("ADDR=%q is invalid, expected host:port (e.g. 127.0.0.1:8081): %v", v, err)
	} else {
		cfg.Addr = v
	}

	if v := get("DB_PATH"); v == "" {
		fail("DB_PATH is required (SQLite file, e.g. /var/lib/pokepoke/dev/pokepoke.db)")
	} else {
		cfg.DBPath = v
	}

	cfg.PokeAPIBaseURL = DefaultPokeAPIBaseURL
	if v := get("POKEAPI_BASE_URL"); v != "" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fail("POKEAPI_BASE_URL=%q is invalid, expected http(s)://host/path (e.g. %s)", v, DefaultPokeAPIBaseURL)
		} else {
			cfg.PokeAPIBaseURL = v
		}
	}

	if v := get("PUBLIC_IMAGE_BASE_URL"); v == "" {
		fail("PUBLIC_IMAGE_BASE_URL is required (e.g. https://pokepoke-dev.duckdns.org/images)")
	} else if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fail("PUBLIC_IMAGE_BASE_URL=%q is invalid, expected http(s)://host/path (e.g. https://pokepoke-dev.duckdns.org/images)", v)
	} else {
		cfg.PublicImageBaseURL = strings.TrimRight(v, "/")
	}

	cfg.SyncEnabled = true
	if v := get("SYNC_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			fail("SYNC_ENABLED=%q is invalid, expected true or false", v)
		}
		cfg.SyncEnabled = b
	}

	if v := get("TRUSTED_PROXY"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			fail("TRUSTED_PROXY=%q is invalid, expected true or false", v)
		}
		cfg.TrustedProxy = b
	}

	for _, id := range strings.Split(get("GOOGLE_CLIENT_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			cfg.GoogleClientIDs = append(cfg.GoogleClientIDs, id)
		}
	}

	cfg.ImageDir = get("IMAGE_DIR")
	if v := get("SERVE_IMAGES"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			fail("SERVE_IMAGES=%q is invalid, expected true or false", v)
		}
		cfg.ServeImages = b
		if b && cfg.ImageDir == "" {
			fail("SERVE_IMAGES=true requires IMAGE_DIR")
		}
	}

	cfg.BackupStatusFile = get("BACKUP_STATUS_FILE")

	topics, err := parsePushTopics(get("PUSH_TOPICS"))
	if err != nil {
		fail("PUSH_TOPICS=%q is invalid: %v", get("PUSH_TOPICS"), err)
	}
	cfg.PushTopics = topics
	cfg.FCMProjectID = get("FCM_PROJECT_ID")
	cfg.FCMCredentialsFile = get("FCM_CREDENTIALS_FILE")
	if len(cfg.PushTopics) > 0 && cfg.FCMProjectID == "" {
		fail("FCM_PROJECT_ID is required when PUSH_TOPICS is set (e.g. pokepoke2026)")
	}

	cfg.AdminUsername = get("ADMIN_USERNAME")
	if cfg.AdminUsername == "" {
		cfg.AdminUsername = "admin"
	}
	// The hash itself is never echoed in an error (it is a secret).
	if v := get("ADMIN_PASSWORD_HASH"); v != "" {
		if _, err := bcrypt.Cost([]byte(v)); err != nil {
			fail("ADMIN_PASSWORD_HASH is not a valid bcrypt hash (expected $2a$/$2b$..., in single quotes in the env file; e.g. from `caddy hash-password`)")
		} else {
			cfg.AdminPasswordHash = v
		}
	}

	if v := get("PUBLIC_BASE_URL"); v != "" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fail("PUBLIC_BASE_URL=%q is invalid, expected http(s)://host (e.g. https://pokepoke-dev.duckdns.org)", v)
		} else {
			cfg.PublicBaseURL = u.Scheme + "://" + u.Host
		}
	} else if u, err := url.Parse(cfg.PublicImageBaseURL); err == nil && u.Host != "" {
		cfg.PublicBaseURL = u.Scheme + "://" + u.Host
	}

	// Like the password hash, the keys are never echoed in an error.
	if v := get("JWT_SIGNING_KEYS"); v == "" {
		fail("JWT_SIGNING_KEYS is required (kid:base64 of at least 32 random bytes, e.g. from `openssl rand -base64 32`)")
	} else if keys, err := parseJWTKeys(v); err != nil {
		fail("JWT_SIGNING_KEYS is invalid: %v", err)
	} else {
		cfg.JWTKeys = keys
	}

	cfg.AccessTokenTTL = defaultAccessTTL
	if v := get("ACCESS_TOKEN_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < minAccessTokenTTL || d > maxAccessTokenTTL {
			fail("ACCESS_TOKEN_TTL=%q is invalid, expected a duration from 1m to 60m (e.g. 15m)", v)
		}
		cfg.AccessTokenTTL = d
	}

	cfg.Apps.Android = appSettings("ANDROID", get, fail)
	cfg.Apps.IOS = appSettings("IOS", get, fail)

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

// appSettings reads the version gate variables of one platform (suffix ANDROID
// or IOS) and reports every problem through fail.
func appSettings(suffix string, get func(string) string, fail func(string, ...any)) appconfig.Settings {
	version := func(key string) (string, appconfig.Version) {
		raw := get(key)
		if raw == "" {
			return "", appconfig.Version{}
		}
		// Only the plain triple: a suffix would be ignored when comparing.
		v, ok := appconfig.ParseVersion(raw)
		if !ok || v.String() != raw {
			fail("%s=%q is invalid, expected MAJOR.MINOR.PATCH (e.g. 1.6.0)", key, raw)
			return "", appconfig.Version{}
		}
		return raw, v
	}
	var s appconfig.Settings
	minRaw, floor := version("APP_MIN_VERSION_" + suffix)
	latestRaw, latest := version("APP_LATEST_VERSION_" + suffix)
	s.MinVersion, s.LatestVersion = minRaw, latestRaw
	if minRaw != "" && latestRaw != "" && floor.Compare(latest) > 0 {
		fail("APP_MIN_VERSION_%s=%s is above APP_LATEST_VERSION_%s=%s: no released app could satisfy it", suffix, minRaw, suffix, latestRaw)
	}
	key := "APP_UPDATE_URL_" + suffix
	if raw := get(key); raw != "" {
		if u, err := url.Parse(raw); err != nil || u.Scheme != "https" || u.Host == "" {
			fail("%s=%q is invalid, expected an https:// URL (the store page of the app)", key, raw)
		} else {
			s.UpdateURL = raw
		}
	}
	return s
}
