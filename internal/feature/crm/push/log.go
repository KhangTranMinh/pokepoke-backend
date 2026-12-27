package push

import (
	"context"
	"log/slog"
)

// LogSender stands in where FCM is not configured (local, CI): it delivers
// nothing and says so.
type LogSender struct{ Log *slog.Logger }

// Send implements Sender. The token is not logged.
func (s LogSender) Send(ctx context.Context, m Message) (string, error) {
	s.Log.WarnContext(ctx, "push not sent: FCM is not configured", "type", m.Data["type"], "messageId", m.Data["messageId"])
	return "log", nil
}
