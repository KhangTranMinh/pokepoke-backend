package logbuf

import (
	"context"
	"log/slog"
)

// Handler is a slog.Handler that passes every record to Inner and captures it in Buffer.
//
// Giống một Timber.Tree gửi log tới hai nơi: stdout (systemd lưu lại, xem bằng journalctl) và RAM cho /admin/monitor/logs.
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
