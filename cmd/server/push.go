package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/config"
)

// pushSender talks to FCM when FCM_PROJECT_ID and its key are there. Without
// them the process still runs and only logs what it would have sent, unless
// PUSH_TOPICS asks for real pushes.
func pushSender(ctx context.Context, cfg config.Config, logger *slog.Logger) (push.Sender, error) {
	if cfg.FCMProjectID != "" {
		creds, err := push.CredentialOptions(cfg.FCMCredentialsFile, os.Getenv("CREDENTIALS_DIRECTORY"))
		if err == nil {
			return push.NewFCMSender(ctx, cfg.FCMProjectID, creds...)
		}
		if len(cfg.PushTopics) > 0 {
			return nil, err
		}
		logger.Warn("FCM not usable: campaign pushes are only logged", "error", err)
		return push.LogSender{Log: logger}, nil
	}
	logger.Info("FCM not configured: campaign pushes are only logged")
	return push.LogSender{Log: logger}, nil
}
