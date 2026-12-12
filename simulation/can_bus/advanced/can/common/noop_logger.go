package common

import "log/slog"

// NewNoopLogger returns a logger that discards every record
func NewNoopLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}
