package httpdispatcher

import (
	"net/http"
	"strings"

	"github.com/Danceiny/httpdispatcher/apimeta"
	"github.com/bytedance/sonic"
)

func dispatcherLogValue(meta *apimeta.MethodMeta, value interface{}) interface{} {
	if meta != nil && meta.SuppressHBLog {
		return redactedLogValue
	}
	if item, ok := value.(httpRespCacheItem); ok {
		// The header is serialized JSON, so field-name redaction cannot reach
		// cookies inside it. Keep only the cache item's shape at this boundary.
		var headers http.Header
		_ = sonic.UnmarshalString(item.Header, &headers)
		return map[string]interface{}{
			"key": item.Key, "bodyBytes": len(item.Body),
			"bodySha256": bodyDigestForLog(item.Body), "headerKeys": headerKeysForLog(headers),
		}
	}
	return redactSensitiveLogValue(value)
}

const redactedLogValue = "[REDACTED]"

func redactSensitiveLogValue(v interface{}) interface{} {
	if v == nil {
		return nil
	}
	raw, err := sonic.ConfigStd.Marshal(v)
	if err != nil {
		return redactedLogValue
	}
	var decoded interface{}
	if err := sonic.ConfigStd.Unmarshal(raw, &decoded); err != nil {
		return redactedLogValue
	}
	return redactSensitiveLogJSON(decoded)
}

func redactSensitiveLogJSON(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		for key, value := range x {
			if isSensitiveLogField(key) {
				x[key] = redactedLogValue
				continue
			}
			x[key] = redactSensitiveLogJSON(value)
		}
		return x
	case []interface{}:
		for i, value := range x {
			x[i] = redactSensitiveLogJSON(value)
		}
		return x
	default:
		return v
	}
}

// isSensitiveLogField answers the "is this field name a secret" question for the
// dispatcher log boundary: a credential-shaped name, or one the host adds through
// Hooks.SensitiveField.
//
// The credential-shaped names are a name-fragment match, so it deliberately fails
// safe: a field such as tokenExpireAt is redacted as well. Non-credential product
// fields stay exact-match in the host's list, so hotelCode and roomKey remain
// readable. Hotel's hook delegates to user/domain.IsCredentialSensitiveField, the
// same authority the HBLog body sanitizer uses, so that the two boundaries never
// disagree about a field (HB-HARDEN-007 #30901: before the delegation a value keyed
// appSecret or clientSecret was written to request and response traces in cleartext
// while the HBLog body path redacted the very same field).
func isSensitiveLogField(key string) bool {
	normalized := normalizeLogFieldName(key)
	if hasCredentialFragment(normalized) {
		return true
	}
	return hk.SensitiveField != nil && hk.SensitiveField(normalized)
}

// credentialNameFragments are the fragments that make a field name credential-
// shaped. It is a copy of user/domain's list, the baseline for a host that installs
// no SensitiveField; log_redaction_contract_test.go checks it against the original,
// and hotel's own hook asks the original, so a fragment added there takes effect
// for hotel at once.
var credentialNameFragments = []string{
	"password",
	"secret",
	"apikey",
	"api_key",
	"api-key",
	"licensekey",
	"license_key",
	"license-key",
	"securitykey",
	"security_key",
	"security-key",
	"token",
	"authorization",
}

func hasCredentialFragment(name string) bool {
	lower := strings.ToLower(name)
	for _, fragment := range credentialNameFragments {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}

func normalizeLogFieldName(key string) string {
	key = strings.ToLower(key)
	key = strings.ReplaceAll(key, "_", "")
	key = strings.ReplaceAll(key, "-", "")
	return key
}
