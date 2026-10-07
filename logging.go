package httpdispatcher

import (
	"context"
	"fmt"
	"log/slog"
)

// Logger is the dispatcher's log sink. Its fields are plain functions rather
// than an interface on purpose: a host installs its own Debugc, Infoc, Warnc and
// Errorc themselves, so a log call in this package is a single call to the host
// function and adds no stack frame. Hosts that attribute a line to its caller by
// walking a fixed number of frames (hotel/common/log does, and alert rules, Sentry
// filters and the per-caller log counter all key on the result) therefore keep
// pointing at the line in this package that logged, which a wrapper method in
// between would silently shift.
//
// Format strings follow fmt.Sprintf. A function left nil keeps the log/slog
// default, so a Logger can override only what it cares about.
type Logger struct {
	// Debug is the context-free variant, used where no request context exists.
	Debug  func(format string, args ...any)
	Debugc func(ctx context.Context, format string, args ...any)
	Infoc  func(ctx context.Context, format string, args ...any)
	Warnc  func(ctx context.Context, format string, args ...any)
	Errorc func(ctx context.Context, format string, args ...any)
}

// lg is the installed Logger. SetLogger writes it once at start-up, before a
// request is served, and every later access only reads it.
var lg = defaultLogger()

// SetLogger installs the functions l provides and keeps the default for the nil
// ones. Call it once during process start-up, before the first request; it is
// not synchronised with logging that is already running.
func SetLogger(l Logger) {
	next := defaultLogger()
	if l.Debug != nil {
		next.Debug = l.Debug
	}
	if l.Debugc != nil {
		next.Debugc = l.Debugc
	}
	if l.Infoc != nil {
		next.Infoc = l.Infoc
	}
	if l.Warnc != nil {
		next.Warnc = l.Warnc
	}
	if l.Errorc != nil {
		next.Errorc = l.Errorc
	}
	lg = next
}

// defaultLogger writes through log/slog's default logger, so a binary that never
// calls SetLogger still gets every line, at the matching level.
func defaultLogger() Logger {
	return Logger{
		Debug: func(format string, args ...any) {
			slog.Debug(fmt.Sprintf(format, args...))
		},
		Debugc: func(ctx context.Context, format string, args ...any) {
			slog.DebugContext(ctx, fmt.Sprintf(format, args...))
		},
		Infoc: func(ctx context.Context, format string, args ...any) {
			slog.InfoContext(ctx, fmt.Sprintf(format, args...))
		},
		Warnc: func(ctx context.Context, format string, args ...any) {
			slog.WarnContext(ctx, fmt.Sprintf(format, args...))
		},
		Errorc: func(ctx context.Context, format string, args ...any) {
			slog.ErrorContext(ctx, fmt.Sprintf(format, args...))
		},
	}
}
