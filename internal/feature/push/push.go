// Package push sends the random-Pokémon notification (docs/api.md §10,
// docs/plan.md §8a): a Sender talking to FCM and the RandomPokemonJob that
// decides when and what to send.
package push

import (
	"context"
	"errors"
	"time"
)

// Message is one data-only message to an FCM topic. The sender adds the
// Android options (priority HIGH, ttl, collapse key).
//
// Tin data-only: FCM không tự hiện notification, app nhận trong onMessageReceived rồi tự dựng.
// Gửi tới topic nên server không cần giữ FCM token của từng máy.
type Message struct {
	Topic       string
	Data        map[string]string
	TTL         time.Duration
	CollapseKey string
}

// Sender delivers a message and returns the id FCM assigned to it.
type Sender interface {
	Send(ctx context.Context, m Message) (messageID string, err error)
}

// ErrPermanent marks a failure that retrying cannot fix (FCM answered 4xx:
// bad topic / payload / credentials). Anything else is retried by the job.
var ErrPermanent = errors.New("push: permanent failure")
