package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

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
