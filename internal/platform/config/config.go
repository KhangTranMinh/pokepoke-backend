// Package config loads and validates the process configuration from
// environment variables (docs/design.md §10).
package config

// Cấu hình của một môi trường. App Android có build flavor (mỗi flavor một APK); backend thì ngược lại:
// CÙNG một binary chạy ở dev / qa / prod, khác nhau chỉ ở biến môi trường.
//   - Máy của bạn: file .env (chép từ .env.example), `make run` nạp.
//   - VPS: /etc/pokepoke/<env>.env, systemd nạp.
// Danh sách biến đầy đủ: docs/design.md §10.

import (
	"errors"
	"fmt"
	"time"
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
	// every image URL in responses starts with it (design.md §5.3).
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

	// CreditWelcome is CREDIT_WELCOME (optional, default 20, 0..1000000): the
	// gift of a new credit account.
	CreditWelcome int64

	// QuizDailyLimit is QUIZ_DAILY_LIMIT (optional, default 10, 0..1000): new
	// quizzes per user and Vietnam day.
	QuizDailyLimit int

	// QuizCredit / QuizRetryCredit are QUIZ_CREDIT and QUIZ_RETRY_CREDIT
	// (optional, default 10 and 5, 0..1000000): earned by a correct answer at
	// the first try / a later one.
	QuizCredit, QuizRetryCredit int64

	// ChatbotCreditCost is CHATBOT_CREDIT_COST (optional, default 1, 0..1000000):
	// what one question the chatbot answers costs.
	ChatbotCreditCost int64
}

// DefaultPokeAPIBaseURL is the production PokeAPI (design.md §10 lists the same
// value for every environment), so VPS env files need not set it.
const DefaultPokeAPIBaseURL = "https://pokeapi.co/api/v2/"

// Limits of CREDIT_WELCOME (docs/design.md §13.4).
const (
	defaultCreditWelcome = 20
	maxCreditWelcome     = 1_000_000
)

// Defaults and limits of the quiz settings (docs/design.md §13.4).
const (
	defaultQuizDailyLimit  = 10
	maxQuizDailyLimit      = 1000
	defaultQuizCredit      = 10
	defaultQuizRetryCredit = 5
	maxQuizCredit          = 1_000_000
)

// Default and limit of CHATBOT_CREDIT_COST (docs/design.md §13.4).
const (
	defaultChatbotCreditCost = 1
	maxChatbotCreditCost     = 1_000_000
)

// Load reads the configuration through getenv (usually os.Getenv). Every
// problem is collected, so one run reports all missing or invalid variables.
//
// Nhận hàm getenv thay vì gọi thẳng os.Getenv, để test truyền vào một map giả. Mỗi nhóm biến một hàm (load.go);
// envReader gom lỗi lại thay vì dừng ở lỗi đầu, nên một lần chạy báo hết mọi biến sai.
func Load(getenv func(string) string) (Config, error) {
	var cfg Config
	r := &envReader{getenv: getenv}
	loadProcess(r, &cfg)
	loadCatalog(r, &cfg)
	cfg.TrustedProxy = r.boolean("TRUSTED_PROXY", false)
	loadImageCache(r, &cfg)
	loadPush(r, &cfg)
	loadAdmin(r, &cfg)
	loadSignIn(r, &cfg)
	loadCredits(r, &cfg)
	if len(r.errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(r.errs...))
	}
	return cfg, nil
}
