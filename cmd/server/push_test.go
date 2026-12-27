package main

import (
	"io"
	"log/slog"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
)

func TestPushSender_WithoutFCMOnlyLogs(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	for _, cfg := range []config.Config{{}, {FCMProjectID: "p"}} {
		s, err := pushSender(t.Context(), cfg, log)
		if _, ok := s.(push.LogSender); !ok || err != nil {
			t.Fatal(s, err)
		}
	}
	if _, err := pushSender(t.Context(), config.Config{FCMProjectID: "p", PushTopics: []config.PushTopic{{Name: "t"}}}, log); err == nil {
		t.Fatal("topic push without credentials must stop the start")
	}
}
