package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNormalizeUnhandledError_RequestCancellation(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, stop := context.WithDeadline(context.Background(), time.Time{})
	defer stop()
	for _, err := range []error{context.Canceled, fmt.Errorf("query: %w", context.Canceled), errors.New("driver: context canceled")} {
		require.Nil(t, normalizeUnhandledError(canceled, err))
		require.Error(t, normalizeUnhandledError(context.Background(), err), "inner cancellation is still an error")
		require.Error(t, normalizeUnhandledError(nil, err))
		require.Error(t, normalizeUnhandledError(deadline, err), "a request deadline is still an error")
	}
	for _, err := range []error{context.DeadlineExceeded, fmt.Errorf("query: %w", context.DeadlineExceeded), errors.New("driver: context deadline exceeded"), errors.New("unrelated failure")} {
		require.Error(t, normalizeUnhandledError(canceled, err))
	}
}

func TestNormalizeUnhandledError_ClientClosedWrite(t *testing.T) {
	reqCtx, cancel := context.WithCancel(context.Background())
	cancel()

	require.Nil(t, normalizeUnhandledError(reqCtx, http.ErrHandlerTimeout),
		"write failure after client abort must not surface as an error")
	require.Nil(t, normalizeUnhandledError(reqCtx,
		fmt.Errorf("write response: %w", http.ErrHandlerTimeout)))
}

func TestNormalizeUnhandledError_NilStaysNil(t *testing.T) {
	require.Nil(t, normalizeUnhandledError(context.Background(), nil))
	require.Nil(t, normalizeUnhandledError(nil, nil))
}
