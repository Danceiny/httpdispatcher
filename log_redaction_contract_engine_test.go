package httpdispatcher

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Negative controls: the contract must not swallow ordinary business fields. The
// fragment predicate is the risky half of the delegation, so these names pin the
// cases the repo has previously called out as over-redaction damage.
func TestRedactSensitiveLogValue_KeepsNonCredentialFieldsReadable(t *testing.T) {
	readable := map[string]any{
		"hotelCode":        "HKG001",
		"roomKey":          "ROOM-1",
		"hotelKey":         "hotel-1",
		"ratePkgId":        "RP-1",
		"currency":         "USD",
		"authorizerRole":   "tenant_admin",
		"keyboardShortcut": "cmd+k",
		"remark":           "guest asked for a late check-in",
	}

	redacted := redactSensitiveLogValue(readable).(map[string]any)
	for name, want := range readable {
		require.Equal(t, want, redacted[name], "%q must stay readable in traces", name)
		require.False(t, isSensitiveLogField(name), "%q must not be classified as a secret", name)
	}
}
