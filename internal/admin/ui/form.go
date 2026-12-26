package ui

// Phần chung của form sửa dữ liệu: hộp xác nhận hai bước, ô chọn, và chống gửi một form hai lần.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"sync"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
)

// Field is a hidden input of a form.
type Field struct{ Name, Value string }

// Change is one line of a confirmation summary.
type Change struct {
	Name, Old, New string
}

// Switch reports whether the change turns something on or off; the "changes"
// template draws such values as pills.
func (c Change) Switch() bool {
	onOff := func(v string) bool { return v == "on" || v == "off" }
	return onOff(c.Old) && onOff(c.New)
}

// Confirm is step one of any write: what will happen and the form doing it.
type Confirm struct {
	Key, Title, Action string
	Changes            []Change
	Warning            string // "" = none
	Note               string
	Fields             []Field
}

// Filter is one link of a row of list filters.
type Filter struct {
	Name, URL string
	Active    bool
}

// Option is a choice of a select.
type Option struct {
	Value, Label string
	Selected     bool
}

// Choices makes options of value / label pairs.
func Choices(selected string, pairs ...[2]string) []Option {
	out := make([]Option, len(pairs))
	for i, p := range pairs {
		out[i] = Option{Value: p[0], Label: p[1], Selected: p[0] == selected}
	}
	return out
}

// StepOptions lists the journey steps; empty, when not "", is a first choice
// of no step.
func StepOptions(selected string, empty string) []Option {
	var out []Option
	if empty != "" {
		out = append(out, Option{Label: empty, Selected: selected == ""})
	}
	for _, s := range journey.Steps() {
		out = append(out, Option{Value: s, Label: journey.Label(s), Selected: s == selected})
	}
	return out
}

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

// PostedIDs reads id and revision; both 0 = a new segment.
func PostedIDs(r *http.Request) (id, revision int64, ok bool) {
	var err1, err2 error
	id, err1 = strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	revision, err2 = strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return id, revision, err1 == nil && err2 == nil && id >= 0 && revision >= 0
}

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
