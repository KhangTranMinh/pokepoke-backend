package config

// Đọc PUSH_TOPICS.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// PushTopic is one FCM topic with its send interval.
type PushTopic struct {
	Name     string
	Interval time.Duration // >= 1 minute, divides 24 hours
}

// topicName is the FCM topic charset (docs/design.md §10).
var topicName = regexp.MustCompile(`^[a-zA-Z0-9\-_.~%]+$`)

// parsePushTopics parses `topic=interval,...` (docs/design.md §10). Every
// problem is returned together.
func parsePushTopics(raw string) ([]PushTopic, error) {
	var (
		out  []PushTopic
		errs []error
		seen = map[string]bool{}
	)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, dur, ok := strings.Cut(part, "=")
		name, dur = strings.TrimSpace(name), strings.TrimSpace(dur)
		if !ok {
			errs = append(errs, fmt.Errorf("%q: expected topic=interval (e.g. random-pokemon-dev=6h)", part))
			continue
		}
		if !topicName.MatchString(name) {
			errs = append(errs, fmt.Errorf("topic %q: only letters, digits and - _ . ~ %% are allowed", name))
			continue
		}
		if seen[name] {
			errs = append(errs, fmt.Errorf("topic %q is listed twice", name))
			continue
		}
		seen[name] = true
		d, err := time.ParseDuration(dur)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("topic %q: interval %q is not a duration (e.g. 5m, 6h)", name, dur))
		case d < time.Minute:
			errs = append(errs, fmt.Errorf("topic %q: interval %s is below 1m", name, d))
		case (24*time.Hour)%d != 0:
			errs = append(errs, fmt.Errorf("topic %q: interval %s does not divide 24h", name, d))
		default:
			out = append(out, PushTopic{Name: name, Interval: d})
		}
	}
	return out, errors.Join(errs...)
}
