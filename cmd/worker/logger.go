package main

import (
	"log/slog"

	temporallog "go.temporal.io/sdk/log"
)

// slogAdapter bridges Temporal's logger interface onto slog so that SDK output
// lands in the same structured stream as ours.
type slogAdapter struct {
	l *slog.Logger
}

func newTemporalLogger(l *slog.Logger) temporallog.Logger {
	return &slogAdapter{l: l.With("src", "temporal")}
}

func (a *slogAdapter) Debug(msg string, keyvals ...any) { a.l.Debug(msg, keyvals...) }
func (a *slogAdapter) Info(msg string, keyvals ...any)  { a.l.Info(msg, keyvals...) }
func (a *slogAdapter) Warn(msg string, keyvals ...any)  { a.l.Warn(msg, keyvals...) }
func (a *slogAdapter) Error(msg string, keyvals ...any) { a.l.Error(msg, keyvals...) }

// With implements Temporal's optional structured-logger extension, so that
// workflow and activity context fields are preserved rather than flattened.
func (a *slogAdapter) With(keyvals ...any) temporallog.Logger {
	return &slogAdapter{l: a.l.With(keyvals...)}
}
