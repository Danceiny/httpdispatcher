package httpdispatcher

import (
	"net/http"
	"strings"
	"testing"
)

// HB-HARDEN-007 (#30901), secret_and_redaction_handling: response bodies and
// header values reach the log stream for every @cache endpoint. Today's PROD
// payloads are search results (90 lines/day, ~1.2KB each), but the same code
// path would publish whatever a future cacheable endpoint returns — and the
// non-JSON branch logs at ERROR, which common/log ships to Sentry and GitHub
// (only Error/Fatal are reported). These helpers keep the log useful (key,
// length, digest) without carrying the payload.
//
// The bounded preview this file used to test is gone: a preview is body content
// on disk, and hotel-be#34987 replaced it with length + digest only.
func TestBodyDigestForLog_DistinguishesBodiesWithoutDisclosingThem(t *testing.T) {
	first := bodyDigestForLog(`{"token":"a"}`)
	second := bodyDigestForLog(`{"token":"b"}`)

	if first == second {
		t.Fatal("different bodies must be distinguishable by digest")
	}
	if len(first) != 12 {
		t.Fatalf("digest length = %d, want 12", len(first))
	}
	if strings.Contains(first, "token") {
		t.Fatal("the digest must not carry any body content")
	}
	if bodyDigestForLog(`{"token":"a"}`) != first {
		t.Fatal("the digest must be stable for the same body")
	}
}

func TestHeaderKeysForLog_OmitsValues(t *testing.T) {
	header := http.Header{}
	header.Set("Set-Cookie", "session=secret-value")
	header.Set("Content-Type", "application/json")
	header.Set("Authorization", "Bearer secret-token")

	got := headerKeysForLog(header)

	if got != "Authorization,Content-Type,Set-Cookie" {
		t.Fatalf("headerKeysForLog = %q, want the sorted names only", got)
	}
	for _, leak := range []string{"secret-value", "secret-token", "Bearer"} {
		if strings.Contains(got, leak) {
			t.Fatalf("header values must never be logged, got %q", got)
		}
	}
	if headerKeysForLog(nil) != "" {
		t.Fatal("no headers must render as an empty list")
	}
}
