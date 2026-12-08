package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoad_ValidConfig(t *testing.T) {
	for _, e := range []string{"local", "dev", "qa", "prod"} {
		cfg, err := Load(env(map[string]string{"ENV": e, "ADDR": " 127.0.0.1:8081 ", "DB_PATH": " /tmp/x.db "}))
		if err != nil {
			t.Fatalf("ENV=%s: unexpected error: %v", e, err)
		}
		if cfg.Env != e || cfg.Addr != "127.0.0.1:8081" || cfg.DBPath != "/tmp/x.db" {
			t.Fatalf("ENV=%s: got %+v", e, cfg)
		}
	}
}

func TestLoad_InvalidConfig(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"missing everything reports all variables", map[string]string{}, []string{"ENV is required", "ADDR is required", "DB_PATH is required"}},
		{"missing ENV", map[string]string{"ADDR": ":8080", "DB_PATH": "x.db"}, []string{"ENV is required"}},
		{"missing DB_PATH", map[string]string{"ENV": "dev", "ADDR": ":8080"}, []string{"DB_PATH is required"}},
		{"missing ADDR", map[string]string{"ENV": "dev", "DB_PATH": "x.db"}, []string{"ADDR is required"}},
		{"unknown ENV", map[string]string{"ENV": "staging", "ADDR": ":8080", "DB_PATH": "x.db"}, []string{`ENV="staging" is invalid`}},
		{"ADDR without port", map[string]string{"ENV": "dev", "ADDR": "localhost", "DB_PATH": "x.db"}, []string{`ADDR="localhost" is invalid`}},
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
