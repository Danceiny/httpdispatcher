package tokenstore

import (
	"context"
	"fmt"
	"log/slog"
)

// Logger is where the stores write the notices and warnings about falling back
// to memory. Its fields are plain functions rather than an interface on purpose:
// a host installs its own Infoc and Warnc themselves, so a log call in this
// package is a single call to the host function and adds no stack frame. A host
// that names the caller of a line by walking a fixed number of frames
// (hotel/common/log does, and alert rules and the per-caller log counter key on
// the result) therefore keeps pointing at the line in this package that logged,
// which a wrapper in between would shift.
//
// Format strings follow fmt.Sprintf. A function left nil keeps the log/slog
// default, so a Logger can override only what it cares about.
type Logger struct {
	Infoc func(ctx context.Context, format string, args ...any)
	Warnc func(ctx context.Context, format string, args ...any)
}

// lg is the installed Logger. SetLogger writes it once at start-up, before a
// store is used, and every later access only reads it.
var lg = defaultLogger()

// SetLogger installs the functions l provides and keeps the default for the nil
// ones. Call it once during process start-up, before the first store is used; it
// is not synchronised with logging that is already running.
func SetLogger(l Logger) {
	next := defaultLogger()
	if l.Infoc != nil {
		next.Infoc = l.Infoc
	}
	if l.Warnc != nil {
		next.Warnc = l.Warnc
	}
	lg = next
}

// defaultLogger writes through log/slog's default logger, so a binary that never
// calls SetLogger still gets every line, at the matching level.
func defaultLogger() Logger {
	return Logger{
		Infoc: func(ctx context.Context, format string, args ...any) {
			slog.InfoContext(ctx, fmt.Sprintf(format, args...))
		},
		Warnc: func(ctx context.Context, format string, args ...any) {
			slog.WarnContext(ctx, fmt.Sprintf(format, args...))
		},
	}
}
