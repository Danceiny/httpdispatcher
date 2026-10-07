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

// isClientClosedWrite reports whether err is the response-write failure that
// go-zero's timeoutWriter returns after the client dropped the connection:
// once r.Context() is Canceled, the writer flips to timedOut and every Write
// returns http.ErrHandlerTimeout. A server-side route timeout would surface as
// context.DeadlineExceeded instead, so Canceled is the client-abort signature.
func isClientClosedWrite(reqCtx context.Context, err error) bool {
	return errors.Is(err, http.ErrHandlerTimeout) &&
		reqCtx != nil &&
		errors.Is(reqCtx.Err(), context.Canceled)
}

func normalizeUnhandledError(reqCtx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if isClientClosedWrite(reqCtx, err) {
		// The handler finished after the caller was gone; the pending write
		// failing is not a dependency or business failure.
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
