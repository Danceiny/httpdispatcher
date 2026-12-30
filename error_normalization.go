package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

var dependencyErrorPatterns = []string{
	"access denied",
	"bad connection",
	"broken pipe",
	"connection refused",
	"connection reset",
	"context deadline exceeded",
	"dial tcp",
	"i/o timeout",
	"invalid connection",
	"lookup ",
	"network is unreachable",
	"no route to host",
	"server has gone away",
	"service unavailable",
	"temporary failure",
	"timeout",
	"token store unavailable",
	"too many connections",
}

// isClientClosedWrite recognizes a failed write or canceled handler only when
// the request itself was canceled. Inner/background cancellations and deadlines
// remain errors. Some drivers preserve only context.Canceled's text.
func isClientClosedWrite(reqCtx context.Context, err error) bool {
	if err == nil || reqCtx == nil || !errors.Is(reqCtx.Err(), context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), context.DeadlineExceeded.Error()) {
		return false
	}
	return errors.Is(err, http.ErrHandlerTimeout) || errors.Is(err, context.Canceled) ||
		strings.Contains(strings.ToLower(err.Error()), context.Canceled.Error())
}

func normalizeUnhandledError(reqCtx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if isClientClosedWrite(reqCtx, err) {
		// Cancellation or a failed write after the caller left is neither a
		// dependency failure nor a business failure.
		return nil
	}
	if f, ok := describe(err); ok {
		return f.Err
	}

	lower := strings.ToLower(err.Error())
	for _, pattern := range dependencyErrorPatterns {
		if strings.Contains(lower, pattern) {
			return wrapAs(KindDependency, err)
		}
	}

	return err
}
