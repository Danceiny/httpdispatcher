package httpdispatcher

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// ---- the redaction hook --------------------------------------------------------

// A host that installs no SensitiveField still gets the credential-shaped names
// redacted; what is sensitive only for its own product it adds.
func TestSensitiveFieldHookAddsToTheCredentialShapedNames(t *testing.T) {
	var asked []string
	withHook(t, func(h *Hooks) {
		h.SensitiveField = func(name string) bool {
			asked = append(asked, name)
			return name == "loyaltynumber"
		}
	})

	assert.True(t, isSensitiveLogField("appSecret"), "credential-shaped")
	assert.True(t, isSensitiveLogField("Loyalty_Number"), "the host's own, asked in its normalised form")
	assert.False(t, isSensitiveLogField("hotelCode"))
	assert.Contains(t, asked, "loyaltynumber", "lower-cased, without '_' and '-'")
	assert.NotContains(t, asked, "appsecret", "a credential-shaped name is decided before the host is asked")

	withHook(t, func(h *Hooks) { h.SensitiveField = nil })
	assert.True(t, isSensitiveLogField("accessToken"))
	assert.True(t, isSensitiveLogField("Authorization"))
	assert.False(t, isSensitiveLogField("loyaltyNumber"), "without the host's list it is readable")
	assert.False(t, isSensitiveLogField("roomKey"))
}
