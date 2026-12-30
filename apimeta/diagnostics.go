package apimeta

import (
	"fmt"
	"log/slog"
)

// warnf receives the two diagnostics ExtractMethodCommentsByFineAndLine emits
// when a method's source file cannot be read or no longer matches the binary.
// The default writes through log/slog; a host installs its own sink with
// SetWarnf.
var warnf = func(format string, args ...any) {
	slog.Warn(fmt.Sprintf(format, args...))
}

// SetWarnf installs the sink for this package's diagnostics; nil restores the
// log/slog default. Call it once during process start-up, before any service is
// registered. Pass the host's Warn function itself rather than a wrapper: a sink
// that attributes a line to its caller by counting stack frames then keeps
// pointing at the line in this package that warned.
func SetWarnf(f func(format string, args ...any)) {
	if f == nil {
		f = func(format string, args ...any) { slog.Warn(fmt.Sprintf(format, args...)) }
	}
	warnf = f
}
