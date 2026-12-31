// Package logbuf keeps the most recent log lines in memory for the /admin log
// page (docs/design.md §8b). Handler wraps an existing slog handler and also
// formats every record as a JSON line into a fixed-size ring buffer. Lines are
// lost on restart (journalctl keeps the full history). Logs never contain
// secrets (design.md §7.7), so they are shown verbatim.
package logbuf

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// DefaultCapacity is the ring size (design.md §8b).
const DefaultCapacity = 2000

// Entry is one captured log line.
type Entry struct {
	ID        uint64 // 1, 2, 3 ... in capture order; stable while the line is in the buffer
	Time      time.Time
	Level     string // DEBUG | INFO | WARN | ERROR
	Message   string
	RequestID string
	JSON      string // the full JSON line
}

// Filter selects entries; a zero Filter matches everything.
type Filter struct {
	MinLevel  string // "" or DEBUG / INFO / WARN / ERROR: at least this severe
	RequestID string // exact match
	Contains  string // case-insensitive substring of the JSON line
}

// Buffer is a goroutine-safe ring of the last N entries.
//
// Ring buffer: đầy thì dòng mới đè dòng cũ nhất, nên bộ nhớ luôn có trần.
type Buffer struct {
	mu      sync.Mutex
	entries []Entry // ring storage, len <= cap
	start   int     // index of the oldest entry once full
	cap     int
	nextID  uint64
}

// NewBuffer returns a buffer holding at most capacity lines (DefaultCapacity when <= 0).
func NewBuffer(capacity int) *Buffer {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	return &Buffer{cap: capacity, nextID: 1}
}

// Len returns how many lines are held.
func (b *Buffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.entries)
}

func (b *Buffer) add(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e.ID = b.nextID
	b.nextID++
	if len(b.entries) < b.cap {
		b.entries = append(b.entries, e)
		return
	}
	b.entries[b.start] = e
	b.start = (b.start + 1) % b.cap
}

// Write implements io.Writer for the capture JSON handler: one call = one line.
func (b *Buffer) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\n")
	var rec struct {
		Time      time.Time `json:"time"`
		Level     string    `json:"level"`
		Msg       string    `json:"msg"`
		RequestID string    `json:"requestId"`
	}
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		// Not expected from slog's JSON handler; keep the raw text anyway.
		rec.Msg = line
	}
	b.add(Entry{Time: rec.Time, Level: rec.Level, Message: rec.Msg, RequestID: rec.RequestID, JSON: line})
	return len(p), nil
}

// LevelRank orders level names; unknown names rank as INFO.
func LevelRank(level string) int {
	switch strings.ToUpper(level) {
	case "DEBUG":
		return 0
	case "WARN":
		return 2
	case "ERROR":
		return 3
	}
	return 1
}

func (f Filter) match(e Entry) bool {
	if f.MinLevel != "" && LevelRank(e.Level) < LevelRank(f.MinLevel) {
		return false
	}
	if f.RequestID != "" && e.RequestID != f.RequestID {
		return false
	}
	if f.Contains != "" && !strings.Contains(strings.ToLower(e.JSON), strings.ToLower(f.Contains)) {
		return false
	}
	return true
}

// Entries returns the entries matching f, newest first.
func (b *Buffer) Entries(f Filter) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Entry
	for i := len(b.entries) - 1; i >= 0; i-- {
		e := b.entries[(b.start+i)%len(b.entries)]
		if f.match(e) {
			out = append(out, e)
		}
	}
	return out
}

// Get returns the entry with the given id if it is still in the buffer.
func (b *Buffer) Get(id uint64) (Entry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.entries {
		if b.entries[i].ID == id {
			return b.entries[i], true
		}
	}
	return Entry{}, false
}

// Handler is a slog.Handler that passes every record to Inner and captures it in Buffer.
//
// Giống một Timber.Tree gửi log tới hai nơi: stdout (systemd lưu lại, xem bằng journalctl) và RAM cho /admin/logs.
type Handler struct {
	inner   slog.Handler
	capture slog.Handler
}

// NewHandler wraps inner. Records inner enables are formatted as JSON into buf.
func NewHandler(inner slog.Handler, buf *Buffer) *Handler {
	return &Handler{inner: inner, capture: slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})}
}

// Enabled reports whether the wrapped handler handles the level.
func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.inner.Enabled(ctx, l) }

// Handle forwards the record to the wrapped handler and captures it.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.inner.Handle(ctx, r)
	if cerr := h.capture.Handle(ctx, r.Clone()); err == nil {
		err = cerr
	}
	return err
}

// WithAttrs returns a handler that adds attrs to both outputs.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{inner: h.inner.WithAttrs(attrs), capture: h.capture.WithAttrs(attrs)}
}

// WithGroup returns a handler that opens a group on both outputs.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{inner: h.inner.WithGroup(name), capture: h.capture.WithGroup(name)}
}
