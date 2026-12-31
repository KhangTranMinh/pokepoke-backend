// Package push sends the random-Pokémon notification (docs/api.md §10,
// docs/design.md §8a): a Sender talking to FCM and the RandomPokemonJob that
// decides when and what to send.
package push

import (
	"context"
	"errors"
	"time"
)

// Message is one data-only message to an FCM topic or to one device token. The
// sender adds the Android options (priority HIGH, ttl, collapse key).
//
// Tin data-only: FCM không tự hiện notification, app nhận trong onMessageReceived rồi tự dựng.
// Push Pokémon gửi tới topic; tin CRM (§21.4) gửi tới token của từng máy.
type Message struct {
	Topic       string
	Token       string // one device instead of a topic; secret, never log it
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

// ErrDeadToken means the token no longer reaches a device: remove it.
var ErrDeadToken = errors.New("push: dead token")

// ErrNotSent marks a temporary failure after which the message surely did not
// go out, so sending it again can not show it twice.
var ErrNotSent = errors.New("push: not sent, try again")
