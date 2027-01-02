package flags

// Một cờ đang bật hay tắt với người gọi: đọc từ RAM.

import (
	"context"
)

// Enabled reports whether key is on for the caller. An unknown key is off.
func (s *Service) Enabled(_ context.Context, key string, subject Subject) bool {
	if _, ok := Lookup(key); !ok {
		return false
	}
	return s.state.Load().enabled(key, subject)
}

// All evaluates every declared key for the caller, from one snapshot.
func (s *Service) All(_ context.Context, subject Subject) map[string]bool {
	snap := s.state.Load()
	out := make(map[string]bool, len(definitions))
	for _, d := range definitions {
		out[d.Key] = snap.enabled(d.Key, subject)
	}
	return out
}

func (p *snapshot) enabled(key string, subject Subject) bool {
	v, ok := p.flags[key]
	if !ok {
		return false
	}
	return evaluate(key, v, subject.UserID != "" && p.users[key][subject.UserID], subject)
}
