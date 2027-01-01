package config

// Mỗi hàm đọc một nhóm biến vào Config.

import (
	"net"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func loadProcess(r *envReader, cfg *Config) {
	switch v := r.get("ENV"); v {
	case "":
		r.fail("ENV is required (one of local, dev, qa, prod)")
	case EnvLocal, EnvDev, EnvQA, EnvProd:
		cfg.Env = v
	default:
		r.fail("ENV=%q is invalid (one of local, dev, qa, prod)", v)
	}

	if v := r.get("ADDR"); v == "" {
		r.fail("ADDR is required (listen address, e.g. 127.0.0.1:8081)")
	} else if _, _, err := net.SplitHostPort(v); err != nil {
		r.fail("ADDR=%q is invalid, expected host:port (e.g. 127.0.0.1:8081): %v", v, err)
	} else {
		cfg.Addr = v
	}

	if cfg.DBPath = r.get("DB_PATH"); cfg.DBPath == "" {
		r.fail("DB_PATH is required (SQLite file, e.g. /var/lib/pokepoke/dev/pokepoke.db)")
	}
}

func loadCatalog(r *envReader, cfg *Config) {
	cfg.PokeAPIBaseURL = DefaultPokeAPIBaseURL
	if v := r.get("POKEAPI_BASE_URL"); v != "" {
		if _, ok := parseHTTPURL(v); !ok {
			r.fail("POKEAPI_BASE_URL=%q is invalid, expected http(s)://host/path (e.g. %s)", v, DefaultPokeAPIBaseURL)
		} else {
			cfg.PokeAPIBaseURL = v
		}
	}

	if v := r.get("PUBLIC_IMAGE_BASE_URL"); v == "" {
		r.fail("PUBLIC_IMAGE_BASE_URL is required (e.g. https://pokepoke-dev.duckdns.org/images)")
	} else if _, ok := parseHTTPURL(v); !ok {
		r.fail("PUBLIC_IMAGE_BASE_URL=%q is invalid, expected http(s)://host/path (e.g. https://pokepoke-dev.duckdns.org/images)", v)
	} else {
		cfg.PublicImageBaseURL = strings.TrimRight(v, "/")
	}

	cfg.SyncEnabled = r.boolean("SYNC_ENABLED", true)
}

func loadImageCache(r *envReader, cfg *Config) {
	cfg.ImageDir = r.get("IMAGE_DIR")
	cfg.ServeImages = r.boolean("SERVE_IMAGES", false)
	if cfg.ServeImages && cfg.ImageDir == "" {
		r.fail("SERVE_IMAGES=true requires IMAGE_DIR")
	}
}

func loadPush(r *envReader, cfg *Config) {
	topics, err := parsePushTopics(r.get("PUSH_TOPICS"))
	if err != nil {
		r.fail("PUSH_TOPICS=%q is invalid: %v", r.get("PUSH_TOPICS"), err)
	}
	cfg.PushTopics = topics
	cfg.FCMProjectID = r.get("FCM_PROJECT_ID")
	cfg.FCMCredentialsFile = r.get("FCM_CREDENTIALS_FILE")
	if len(cfg.PushTopics) > 0 && cfg.FCMProjectID == "" {
		r.fail("FCM_PROJECT_ID is required when PUSH_TOPICS is set (e.g. pokepoke2026)")
	}
}

// loadAdmin needs PublicImageBaseURL, the fallback of PUBLIC_BASE_URL.
func loadAdmin(r *envReader, cfg *Config) {
	cfg.BackupStatusFile = r.get("BACKUP_STATUS_FILE")
	cfg.AdminUsername = r.get("ADMIN_USERNAME")
	if cfg.AdminUsername == "" {
		cfg.AdminUsername = "admin"
	}
	// The hash itself is never echoed in an error (it is a secret).
	if v := r.get("ADMIN_PASSWORD_HASH"); v != "" {
		if _, err := bcrypt.Cost([]byte(v)); err != nil {
			r.fail("ADMIN_PASSWORD_HASH is not a valid bcrypt hash (expected $2a$/$2b$..., in single quotes in the env file; e.g. from `caddy hash-password`)")
		} else {
			cfg.AdminPasswordHash = v
		}
	}

	if v := r.get("PUBLIC_BASE_URL"); v != "" {
		if u, ok := parseHTTPURL(v); !ok {
			r.fail("PUBLIC_BASE_URL=%q is invalid, expected http(s)://host (e.g. https://pokepoke-dev.duckdns.org)", v)
		} else {
			cfg.PublicBaseURL = u.Scheme + "://" + u.Host
		}
	} else if u, err := url.Parse(cfg.PublicImageBaseURL); err == nil && u.Host != "" {
		cfg.PublicBaseURL = u.Scheme + "://" + u.Host
	}
}

func loadSignIn(r *envReader, cfg *Config) {
	for _, id := range strings.Split(r.get("GOOGLE_CLIENT_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			cfg.GoogleClientIDs = append(cfg.GoogleClientIDs, id)
		}
	}

	// Like the password hash, the keys are never echoed in an error.
	if v := r.get("JWT_SIGNING_KEYS"); v == "" {
		r.fail("JWT_SIGNING_KEYS is required (kid:base64 of at least 32 random bytes, e.g. from `openssl rand -base64 32`)")
	} else if keys, err := parseJWTKeys(v); err != nil {
		r.fail("JWT_SIGNING_KEYS is invalid: %v", err)
	} else {
		cfg.JWTKeys = keys
	}

	cfg.AccessTokenTTL = defaultAccessTTL
	if v := r.get("ACCESS_TOKEN_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < minAccessTokenTTL || d > maxAccessTokenTTL {
			r.fail("ACCESS_TOKEN_TTL=%q is invalid, expected a duration from 1m to 60m (e.g. 15m)", v)
		}
		cfg.AccessTokenTTL = d
	}
}

func loadCredits(r *envReader, cfg *Config) {
	cfg.CreditWelcome = r.wholeNumber("CREDIT_WELCOME", defaultCreditWelcome, maxCreditWelcome)
	cfg.QuizDailyLimit = int(r.wholeNumber("QUIZ_DAILY_LIMIT", defaultQuizDailyLimit, maxQuizDailyLimit))
	cfg.QuizCredit = r.wholeNumber("QUIZ_CREDIT", defaultQuizCredit, maxQuizCredit)
	cfg.QuizRetryCredit = r.wholeNumber("QUIZ_RETRY_CREDIT", defaultQuizRetryCredit, maxQuizCredit)
	cfg.ChatbotCreditCost = r.wholeNumber("CHATBOT_CREDIT_COST", defaultChatbotCreditCost, maxChatbotCreditCost)
}
