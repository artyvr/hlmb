package observability

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// LogEntry is a structured log record captured for the admin UI.
type LogEntry struct {
	Time    string         `json:"time"`
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// RingBuffer keeps the most recent log entries in memory.
type RingBuffer struct {
	mu    sync.Mutex
	max   int
	items []LogEntry
}

func NewRingBuffer(max int) *RingBuffer {
	if max <= 0 {
		max = 500
	}
	return &RingBuffer{max: max, items: make([]LogEntry, 0, max)}
}

func (b *RingBuffer) Add(e LogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) >= b.max {
		copy(b.items, b.items[1:])
		b.items[len(b.items)-1] = e
		return
	}
	b.items = append(b.items, e)
}

func (b *RingBuffer) List(limit int) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limit <= 0 || limit > len(b.items) {
		limit = len(b.items)
	}
	start := len(b.items) - limit
	out := make([]LogEntry, limit)
	copy(out, b.items[start:])
	// newest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// TeeHandler fans out log records to a primary handler and captures them in a ring buffer.
type TeeHandler struct {
	primary slog.Handler
	buf     *RingBuffer
	attrs   []slog.Attr
	group   string
}

func NewTeeHandler(primary slog.Handler, buf *RingBuffer) *TeeHandler {
	return &TeeHandler{primary: primary, buf: buf}
}

func (h *TeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.primary.Enabled(ctx, level)
}

func (h *TeeHandler) Handle(ctx context.Context, r slog.Record) error {
	entry := LogEntry{
		Time:    r.Time.UTC().Format(time.RFC3339Nano),
		Level:   r.Level.String(),
		Message: r.Message,
		Attrs:   map[string]any{},
	}
	for _, a := range h.attrs {
		appendAttr(entry.Attrs, h.group, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(entry.Attrs, h.group, a)
		return true
	})
	if len(entry.Attrs) == 0 {
		entry.Attrs = nil
	}
	h.buf.Add(entry)
	return h.primary.Handle(ctx, r)
}

func (h *TeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &TeeHandler{primary: h.primary.WithAttrs(attrs), buf: h.buf, attrs: append(append([]slog.Attr{}, h.attrs...), attrs...), group: h.group}
}

func (h *TeeHandler) WithGroup(name string) slog.Handler {
	g := name
	if h.group != "" {
		g = h.group + "." + name
	}
	return &TeeHandler{primary: h.primary.WithGroup(name), buf: h.buf, attrs: append([]slog.Attr{}, h.attrs...), group: g}
}

func appendAttr(dst map[string]any, group string, a slog.Attr) {
	key := a.Key
	if key == "" {
		return
	}
	if group != "" {
		key = group + "." + key
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		dst[key] = v.String()
	case slog.KindInt64:
		dst[key] = v.Int64()
	case slog.KindUint64:
		dst[key] = v.Uint64()
	case slog.KindFloat64:
		dst[key] = v.Float64()
	case slog.KindBool:
		dst[key] = v.Bool()
	case slog.KindDuration:
		dst[key] = v.Duration().String()
	case slog.KindTime:
		dst[key] = v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		dst[key] = v.Any()
	default:
		dst[key] = v.String()
	}
}
