package config

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/appconfig"
)

// testJWTKeys is a fixed fake signing key (32 bytes).
var testJWTKeys = "t1:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

// env is a getenv over m. JWT_SIGNING_KEYS is required, so it defaults to
// testJWTKeys unless m sets it (even to "").
func env(m map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := m[k]; ok || k != "JWT_SIGNING_KEYS" {
			return v
		}
		return testJWTKeys
	}
}

func TestLoad_ValidConfig(t *testing.T) {
	for _, e := range []string{"local", "dev", "qa", "prod"} {
		cfg, err := Load(env(map[string]string{"ENV": e, "ADDR": " 127.0.0.1:8081 ", "DB_PATH": " /tmp/x.db ", "PUBLIC_IMAGE_BASE_URL": " http://img.test/images/ "}))
		if err != nil {
			t.Fatalf("ENV=%s: unexpected error: %v", e, err)
		}
		if cfg.Env != e || cfg.Addr != "127.0.0.1:8081" || cfg.DBPath != "/tmp/x.db" || cfg.PublicImageBaseURL != "http://img.test/images" || !cfg.SyncEnabled {
			t.Fatalf("ENV=%s: got %+v", e, cfg)
		}
	}
}

func TestLoad_PokeAPIBaseURL(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
	cfg, err := Load(env(base))
	if err != nil || cfg.PokeAPIBaseURL != DefaultPokeAPIBaseURL {
		t.Fatalf("default: cfg=%+v err=%v", cfg, err)
	}
	base["POKEAPI_BASE_URL"] = " http://127.0.0.1:9999/api/v2/ "
	cfg, err = Load(env(base))
	if err != nil || cfg.PokeAPIBaseURL != "http://127.0.0.1:9999/api/v2/" {
		t.Fatalf("override: cfg=%+v err=%v", cfg, err)
	}
	for _, bad := range []string{"pokeapi.co/api/v2", "ftp://x/y", "http://"} {
		base["POKEAPI_BASE_URL"] = bad
		if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "POKEAPI_BASE_URL") {
			t.Errorf("POKEAPI_BASE_URL=%q: err=%v", bad, err)
		}
	}
}

func TestLoad_InvalidConfig(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"missing everything reports all variables", map[string]string{}, []string{"ENV is required", "ADDR is required", "DB_PATH is required", "PUBLIC_IMAGE_BASE_URL is required"}},
		{"missing ENV", map[string]string{"ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}, []string{"ENV is required"}},
		{"missing DB_PATH", map[string]string{"ENV": "dev", "ADDR": ":8080"}, []string{"DB_PATH is required"}},
		{"missing ADDR", map[string]string{"ENV": "dev", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}, []string{"ADDR is required"}},
		{"unknown ENV", map[string]string{"ENV": "staging", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}, []string{`ENV="staging" is invalid`}},
		{"ADDR without port", map[string]string{"ENV": "dev", "ADDR": "localhost", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}, []string{`ADDR="localhost" is invalid`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(tt.env))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

func TestLoad_PublicImageBaseURLRequiredAndValidated(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db"}
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "PUBLIC_IMAGE_BASE_URL is required") {
		t.Fatalf("missing: err=%v", err)
	}
	for _, bad := range []string{"img.test/images", "ftp://x/y", "http://"} {
		base["PUBLIC_IMAGE_BASE_URL"] = bad
		if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "PUBLIC_IMAGE_BASE_URL") {
			t.Errorf("PUBLIC_IMAGE_BASE_URL=%q: err=%v", bad, err)
		}
	}
}

func TestLoad_SyncEnabled(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
	for v, want := range map[string]bool{"": true, "true": true, "1": true, "false": false, "FALSE": false, "0": false} {
		base["SYNC_ENABLED"] = v
		cfg, err := Load(env(base))
		if err != nil || cfg.SyncEnabled != want {
			t.Errorf("SYNC_ENABLED=%q: enabled=%v err=%v, want %v", v, cfg.SyncEnabled, err, want)
		}
	}
	base["SYNC_ENABLED"] = "maybe"
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "SYNC_ENABLED") {
		t.Errorf("invalid SYNC_ENABLED: err=%v", err)
	}
}

func TestLoad_ImageDirAndServeImages(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
	cfg, err := Load(env(base))
	if err != nil || cfg.ImageDir != "" || cfg.ServeImages {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	base["SERVE_IMAGES"] = "true"
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "requires IMAGE_DIR") {
		t.Fatalf("serve without dir: %v", err)
	}
	base["IMAGE_DIR"] = "/srv/x"
	cfg, err = Load(env(base))
	if err != nil || cfg.ImageDir != "/srv/x" || !cfg.ServeImages {
		t.Fatalf("%+v %v", cfg, err)
	}
	base["SERVE_IMAGES"] = "maybe"
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "SERVE_IMAGES") {
		t.Fatalf("invalid: %v", err)
	}
}

func TestLoad_TrustedProxy(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
	if cfg, err := Load(env(base)); err != nil || cfg.TrustedProxy {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	base["TRUSTED_PROXY"] = "true"
	if cfg, err := Load(env(base)); err != nil || !cfg.TrustedProxy {
		t.Fatalf("%+v %v", cfg, err)
	}
	base["TRUSTED_PROXY"] = "yes-please"
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXY") {
		t.Fatalf("%v", err)
	}
}

func TestLoad_GoogleClientIDs(t *testing.T) {
	base := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
	if cfg, err := Load(env(base)); err != nil || len(cfg.GoogleClientIDs) != 0 {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	base["GOOGLE_CLIENT_IDS"] = " a.apps.googleusercontent.com , ,b.apps.googleusercontent.com,"
	cfg, err := Load(env(base))
	if err != nil || len(cfg.GoogleClientIDs) != 2 || cfg.GoogleClientIDs[0] != "a.apps.googleusercontent.com" || cfg.GoogleClientIDs[1] != "b.apps.googleusercontent.com" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestLoad_PushTopics(t *testing.T) {
	base := func(extra map[string]string) map[string]string {
		m := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	t.Run("empty disables push and needs no project", func(t *testing.T) {
		cfg, err := Load(env(base(nil)))
		if err != nil || len(cfg.PushTopics) != 0 {
			t.Fatalf("cfg=%+v err=%v", cfg, err)
		}
	})
	t.Run("valid list", func(t *testing.T) {
		cfg, err := Load(env(base(map[string]string{
			"PUSH_TOPICS":          " random-pokemon-qa=6h , random-pokemon-stg=5m ,",
			"FCM_PROJECT_ID":       " pokepoke2026 ",
			"FCM_CREDENTIALS_FILE": " /tmp/k.json ",
		})))
		if err != nil {
			t.Fatal(err)
		}
		want := []PushTopic{{"random-pokemon-qa", 6 * time.Hour}, {"random-pokemon-stg", 5 * time.Minute}}
		if !reflect.DeepEqual(cfg.PushTopics, want) || cfg.FCMProjectID != "pokepoke2026" || cfg.FCMCredentialsFile != "/tmp/k.json" {
			t.Errorf("cfg = %+v", cfg)
		}
	})
	for _, tt := range []struct{ name, topics, project, want string }{
		{"project required with topics", "a=6h", "", "FCM_PROJECT_ID is required"},
		{"missing equals", "random-pokemon-dev", "p", "expected topic=interval"},
		{"bad duration", "a=soon", "p", "not a duration"},
		{"below one minute", "a=30s", "p", "below 1m"},
		{"does not divide 24h", "a=7h", "p", "does not divide 24h"},
		{"does not divide 24h (minutes)", "a=7m", "p", "does not divide 24h"},
		{"zero", "a=0s", "p", "below 1m"},
		{"bad topic charset", "random pokemon=6h", "p", "only letters"},
		{"empty topic name", "=6h", "p", "only letters"},
		{"duplicate topic", "a=6h,a=12h", "p", "listed twice"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(base(map[string]string{"PUSH_TOPICS": tt.topics, "FCM_PROJECT_ID": tt.project})))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	t.Run("24h and 1m are valid bounds", func(t *testing.T) {
		if _, err := Load(env(base(map[string]string{"PUSH_TOPICS": "a=24h,b=1m", "FCM_PROJECT_ID": "p"}))); err != nil {
			t.Fatal(err)
		}
	})
}

func adminBase() map[string]string {
	return map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "https://pokepoke-dev.duckdns.org/images"}
}

func TestLoad_AdminDisabledByDefault(t *testing.T) {
	cfg, err := Load(env(adminBase()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminPasswordHash != "" || cfg.AdminUsername != "admin" {
		t.Fatalf("admin = %q / %q, want disabled with default username", cfg.AdminUsername, cfg.AdminPasswordHash)
	}
}

func TestLoad_AdminValidBcryptHashAccepted(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	m := adminBase()
	m["ADMIN_PASSWORD_HASH"] = " " + string(hash) + " "
	m["ADMIN_USERNAME"] = "boss"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminPasswordHash != string(hash) || cfg.AdminUsername != "boss" {
		t.Fatalf("admin = %q / %q", cfg.AdminUsername, cfg.AdminPasswordHash)
	}
}

func TestLoad_AdminInvalidHashFailsWithoutEchoingIt(t *testing.T) {
	for _, bad := range []string{"plaintext-password", "$2a$14$tooshort", "$argon2id$v=19$m=65536,t=3,p=4$abc$def"} {
		m := adminBase()
		m["ADMIN_PASSWORD_HASH"] = bad
		_, err := Load(env(m))
		if err == nil || !strings.Contains(err.Error(), "ADMIN_PASSWORD_HASH") {
			t.Fatalf("hash %q: err = %v", bad, err)
		}
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("error echoes the hash: %v", err)
		}
	}
}

func TestLoad_PublicBaseURL(t *testing.T) {
	cfg, err := Load(env(adminBase()))
	if err != nil || cfg.PublicBaseURL != "https://pokepoke-dev.duckdns.org" {
		t.Fatalf("derived: %q, %v", cfg.PublicBaseURL, err)
	}
	m := adminBase()
	m["PUBLIC_BASE_URL"] = "https://other.example/"
	cfg, err = Load(env(m))
	if err != nil || cfg.PublicBaseURL != "https://other.example" {
		t.Fatalf("explicit: %q, %v", cfg.PublicBaseURL, err)
	}
	m["PUBLIC_BASE_URL"] = "not a url"
	if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL") {
		t.Fatalf("invalid: err = %v", err)
	}
}

func TestLoad_BackupStatusFileIsOptional(t *testing.T) {
	cfg, err := Load(env(adminBase()))
	if err != nil || cfg.BackupStatusFile != "" {
		t.Fatalf("default: %q, %v", cfg.BackupStatusFile, err)
	}
	m := adminBase()
	m["BACKUP_STATUS_FILE"] = " /var/lib/pokepoke/backup-status.json "
	if cfg, err = Load(env(m)); err != nil || cfg.BackupStatusFile != "/var/lib/pokepoke/backup-status.json" {
		t.Fatalf("set: %q, %v", cfg.BackupStatusFile, err)
	}
}

func TestLoad_JWTSigningKeys(t *testing.T) {
	long := []byte("0123456789abcdef0123456789abcdef-and-more\xfb\xff")
	other := []byte("abcdefghijklmnopqrstuvwxyz012345")
	load := func(v string) (Config, error) {
		m := adminBase()
		m["JWT_SIGNING_KEYS"] = v
		return Load(env(m))
	}

	t.Run("keys in any base64 alphabet, order kept", func(t *testing.T) {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			cfg, err := load(" new_1:" + enc.EncodeToString(long) + " , old-2:" + enc.EncodeToString(other) + ", ")
			if err != nil {
				t.Fatal(err)
			}
			want := []JWTKey{{ID: "new_1", Secret: long}, {ID: "old-2", Secret: other}}
			if !reflect.DeepEqual(cfg.JWTKeys, want) {
				t.Fatalf("got %d keys", len(cfg.JWTKeys))
			}
		}
	})

	good := base64.StdEncoding.EncodeToString(other)
	short := base64.StdEncoding.EncodeToString(other[:31])
	for name, tt := range map[string]struct{ value, want string }{
		"empty":          {"", "JWT_SIGNING_KEYS is required"},
		"only commas":    {" , ", "no key listed"},
		"no kid":         {good, "expected kid:base64"},
		"empty kid":      {":" + good, "expected kid:base64"},
		"kid charset":    {"a.b:" + good, "expected kid:base64"},
		"kid too long":   {strings.Repeat("k", 33) + ":" + good, "expected kid:base64"},
		"reversed":       {good + ":k1", "expected kid:base64"},
		"duplicate kid":  {"k1:" + good + ",k1:" + good, "already used"},
		"not base64":     {"k1:!!!notbase64", "not valid base64"},
		"short key":      {"k1:" + short, "at least 32"},
		"second invalid": {"k1:" + good + ",k2:" + short, "entry 2"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(tt.value)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			for _, secret := range []string{good, short, "notbase64"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error echoes key material: %v", err)
				}
			}
		})
	}
}

func TestLoad_AccessTokenTTL(t *testing.T) {
	for v, want := range map[string]time.Duration{"": 15 * time.Minute, "1m": time.Minute, "30m": 30 * time.Minute, "1h": time.Hour} {
		m := adminBase()
		m["ACCESS_TOKEN_TTL"] = v
		if cfg, err := Load(env(m)); err != nil || cfg.AccessTokenTTL != want {
			t.Errorf("%q: %v %v", v, cfg.AccessTokenTTL, err)
		}
	}
	for _, bad := range []string{"15", "soon", "59s", "61m", "0", "-5m"} {
		m := adminBase()
		m["ACCESS_TOKEN_TTL"] = bad
		if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), "ACCESS_TOKEN_TTL") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestLoad_AppVersionGate(t *testing.T) {
	load := func(extra map[string]string) (Config, error) {
		m := map[string]string{"ENV": "dev", "ADDR": ":8080", "DB_PATH": "x.db", "PUBLIC_IMAGE_BASE_URL": "http://img.test/images"}
		for k, v := range extra {
			m[k] = v
		}
		return Load(env(m))
	}

	t.Run("all optional", func(t *testing.T) {
		cfg, err := load(nil)
		if err != nil || cfg.Apps != (appconfig.Policy{}) {
			t.Fatalf("apps=%+v err=%v", cfg.Apps, err)
		}
	})
	t.Run("both platforms are read", func(t *testing.T) {
		cfg, err := load(map[string]string{
			"APP_MIN_VERSION_ANDROID": " 1.6.0 ", "APP_LATEST_VERSION_ANDROID": "1.6.0", "APP_UPDATE_URL_ANDROID": "https://play.example/a",
			"APP_MIN_VERSION_IOS": "2.0.0", "APP_LATEST_VERSION_IOS": "2.1.0", "APP_UPDATE_URL_IOS": "https://apps.example/i",
		})
		want := appconfig.Policy{
			Android: appconfig.Settings{MinVersion: "1.6.0", LatestVersion: "1.6.0", UpdateURL: "https://play.example/a"},
			IOS:     appconfig.Settings{MinVersion: "2.0.0", LatestVersion: "2.1.0", UpdateURL: "https://apps.example/i"},
		}
		if err != nil || cfg.Apps != want {
			t.Fatalf("apps=%+v err=%v", cfg.Apps, err)
		}
	})

	invalid := []struct{ key, value string }{
		{"APP_MIN_VERSION_ANDROID", "1.6"},
		{"APP_MIN_VERSION_IOS", "1.6.0-beta"},
		{"APP_LATEST_VERSION_ANDROID", "v1.6.0"},
		{"APP_LATEST_VERSION_IOS", "01.6.0"},
		{"APP_UPDATE_URL_ANDROID", "http://play.example/a"},
		{"APP_UPDATE_URL_IOS", "apps.example/i"},
	}
	for _, c := range invalid {
		t.Run(c.key+" "+c.value+" is rejected", func(t *testing.T) {
			if _, err := load(map[string]string{c.key: c.value}); err == nil || !strings.Contains(err.Error(), c.key) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	t.Run("minimum above latest is rejected", func(t *testing.T) {
		_, err := load(map[string]string{"APP_MIN_VERSION_IOS": "1.10.0", "APP_LATEST_VERSION_IOS": "1.9.0"})
		if err == nil || !strings.Contains(err.Error(), "APP_MIN_VERSION_IOS") {
			t.Fatalf("err=%v", err)
		}
	})
}
