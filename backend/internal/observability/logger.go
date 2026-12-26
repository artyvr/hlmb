// Package observability provides structured logging helpers.
package observability

import (
	"io"
	"log/slog"
	"strings"
)

// NewLogger builds a slog.Logger with the requested level and format.
func NewLogger(w io.Writer, level, format string) *slog.Logger {
	return NewLoggerWithBuffer(w, level, format, nil)
}

// NewLoggerWithBuffer builds a slog.Logger and optionally captures records into buf.
func NewLoggerWithBuffer(w io.Writer, level, format string, buf *RingBuffer) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: lvl}
	var handler slog.Handler
	if strings.EqualFold(format, "text") {
		handler = slog.NewTextHandler(w, opts)
	} else {
		handler = slog.NewJSONHandler(w, opts)
	}
	if buf != nil {
		handler = NewTeeHandler(handler, buf)
	}
	return slog.New(handler)
}
