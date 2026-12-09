// Package config loads and validates the process configuration from
// environment variables (docs/plan.md §10).
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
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

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}
