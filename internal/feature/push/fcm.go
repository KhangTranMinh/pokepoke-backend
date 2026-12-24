package push

// Gọi FCM HTTP v1 bằng thư viện Google. Khóa service account là bí mật: trên VPS systemd đưa file vào
// $CREDENTIALS_DIRECTORY, không nằm trong repo.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"google.golang.org/api/fcm/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

// fcmScope is the only scope the sender needs.
const fcmScope = "https://www.googleapis.com/auth/firebase.messaging"

// credentialsName is the file systemd LoadCredential= provides (deploy.md §8.1).
const credentialsName = "fcm.json"

// FCMSender sends through FCM HTTP v1
// (POST /v1/projects/<project>/messages:send).
type FCMSender struct {
	svc     *fcm.ProjectsMessagesService
	project string
}

// NewFCMSender builds the sender. opts carry the authentication (see
// CredentialOptions); tests pass option.WithEndpoint + option.WithHTTPClient so
// nothing reaches the network.
func NewFCMSender(ctx context.Context, projectID string, opts ...option.ClientOption) (*FCMSender, error) {
	svc, err := fcm.NewService(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("fcm service: %w", err)
	}
	return &FCMSender{svc: fcm.NewProjectsService(svc).Messages, project: projectID}, nil
}

// CredentialOptions returns the client options that authenticate with the
// service account key at file, or at $CREDENTIALS_DIRECTORY/fcm.json when file
// is empty (credentialsDir is the value of CREDENTIALS_DIRECTORY). The file is
// checked here so a missing key stops the process at startup. The content is
// never logged or returned in an error.
func CredentialOptions(file, credentialsDir string) ([]option.ClientOption, error) {
	if file == "" {
		if credentialsDir == "" {
			return nil, errors.New("no FCM credentials: set FCM_CREDENTIALS_FILE or load the key with systemd LoadCredential=fcm.json (CREDENTIALS_DIRECTORY is empty)")
		}
		file = filepath.Join(credentialsDir, credentialsName)
	}
	f, err := os.Open(file) //nolint:gosec // path comes from operator config (env / systemd), not from a request
	if err != nil {
		return nil, fmt.Errorf("open FCM credentials file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close FCM credentials file: %w", err)
	}
	return []option.ClientOption{
		option.WithAuthCredentialsFile(option.ServiceAccount, file),
		option.WithScopes(fcmScope),
	}, nil
}

// Send implements Sender. 4xx answers other than 429 are ErrPermanent;
// 5xx, 429 and network errors are returned as they are (the job retries them).
func (s *FCMSender) Send(ctx context.Context, m Message) (string, error) {
	req := &fcm.SendMessageRequest{Message: &fcm.Message{
		Topic: m.Topic,
		Data:  m.Data,
		Android: &fcm.AndroidConfig{
			Priority:    "HIGH",
			Ttl:         fmt.Sprintf("%ds", int64(m.TTL.Seconds())),
			CollapseKey: m.CollapseKey,
		},
	}}
	res, err := s.svc.Send("projects/"+s.project, req).Context(ctx).Do()
	if err != nil {
		var gerr *googleapi.Error
		if errors.As(err, &gerr) && gerr.Code >= 400 && gerr.Code < 500 && gerr.Code != http.StatusTooManyRequests {
			return "", fmt.Errorf("fcm answered %d: %w: %w", gerr.Code, ErrPermanent, err)
		}
		return "", fmt.Errorf("fcm send: %w", err)
	}
	return res.Name, nil
}
