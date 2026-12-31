package form

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"sync"
)

var nonceShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewNonce is the one-use mark of a confirmation form.
func NewNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ValidNonce reports whether s has the shape NewNonce makes.
func ValidNonce(s string) bool { return nonceShape.MatchString(s) }

// OnceRuns runs the work of a submitted form once per nonce. A repeat (double
// click, back button, reload) waits for the first run and gets its result.
// Kept in memory: a restart also ends every session, and with it every form.
type OnceRuns struct {
	mu sync.Mutex
	m  map[string]*onceRun
}

type onceRun struct {
	done   chan struct{}
	result any
	err    error
}

// Do returns the result of fn for key; first is false for a repeat. A failed
// run is forgotten, so the form can be sent again.
func (o *OnceRuns) Do(ctx context.Context, key string, fn func() (any, error)) (result any, first bool, err error) {
	o.mu.Lock()
	if o.m == nil {
		o.m = map[string]*onceRun{}
	}
	run, repeat := o.m[key]
	if !repeat {
		run = &onceRun{done: make(chan struct{})}
		o.m[key] = run
	}
	o.mu.Unlock()
	if repeat {
		select {
		case <-run.done:
			return run.result, false, run.err
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	defer close(run.done)
	run.result, run.err = fn()
	if run.err != nil {
		o.mu.Lock()
		delete(o.m, key)
		o.mu.Unlock()
	}
	return run.result, true, run.err
}

// Started reports whether key is running or has succeeded.
func (o *OnceRuns) Started(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.m[key]
	return ok
}

// Result returns what the finished run of key returned.
func (o *OnceRuns) Result(key string) (any, bool) {
	o.mu.Lock()
	run, ok := o.m[key]
	o.mu.Unlock()
	if !ok {
		return nil, false
	}
	select {
	case <-run.done:
		return run.result, run.err == nil
	default:
		return nil, false
	}
}
