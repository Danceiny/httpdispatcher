package httpdispatcher

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/bytedance/sonic/decoder"
)

// decodeErr runs the same stream decode the struct-param path uses, so the
// tests below see the exact error shapes production sees.
func decodeErr(body string) error {
	var in struct {
		Account  string `json:"account"`
		Password string `json:"password"`
		Tenant   string `json:"tenant"`
	}
	return decoder.NewStreamDecoder(strings.NewReader(body)).Decode(&in)
}

// TestSanitizeDecodeErrorDropsBodyFragments pins the #35162 boundary: raw sonic
// errors embed a window of the request body (the password here), and the
// sanitized text must carry neither the window nor any other fragment — only
// the error kind and the offset.
func TestSanitizeDecodeErrorDropsBodyFragments(t *testing.T) {
	const password = "s3cr3t-probe-35162"
	bodies := map[string]string{
		"syntax trailing comma":  `{"account":"alice@corp.example","password":"` + password + `",}`,
		"syntax unquoted key":    `{account:"alice","password":"` + password + `"}`,
		"mismatch number→string": `{"account":"alice","password":"` + password + `","tenant":123}`,
	}
	for name, body := range bodies {
		raw := decodeErr(body)
		if raw == nil {
			t.Fatalf("%s: expected a decode error", name)
		}
		if !strings.Contains(raw.Error(), password) {
			t.Logf("%s: raw error carries no password fragment (%v); sonic may have stopped embedding the body — sanitize is still required", name, raw)
		}
		got := sanitizeDecodeError(raw)
		if strings.Contains(got.Error(), password) || strings.Contains(got.Error(), "alice@corp.example") || strings.Contains(got.Error(), `"`) {
			t.Fatalf("%s: sanitized error still carries body content: %v", name, got)
		}
		if !strings.HasPrefix(got.Error(), "json syntax error at offset ") && !strings.HasPrefix(got.Error(), "json type mismatch at offset ") {
			t.Fatalf("%s: sanitized error is not the fixed shape: %v", name, got)
		}
		if got.Error() == raw.Error() {
			t.Fatalf("%s: sanitize left the raw (body-carrying) text in place: %v", name, got)
		}
	}
}

// TestSanitizeDecodeErrorCoversBothErrorForms pins why both the value and the
// pointer form are matched: sonic returns SyntaxError as a value but
// MismatchTypeError as a *MismatchTypeError (ErrorMismatch).
func TestSanitizeDecodeErrorCoversBothErrorForms(t *testing.T) {
	syntaxBody := `{"account":"alice","password":"p","tenant":"t1",}`
	var syntax decoder.SyntaxError
	if !errors.As(decodeErr(syntaxBody), &syntax) {
		t.Fatalf("expected a value SyntaxError from %q", syntaxBody)
	}
	mismatchBody := `{"account":"alice","password":"p","tenant":123}`
	err := decodeErr(mismatchBody)
	var mismatchValue decoder.MismatchTypeError
	var mismatchPtr *decoder.MismatchTypeError
	if !errors.As(err, &mismatchPtr) {
		t.Fatalf("expected a *MismatchTypeError from %q, got %T", mismatchBody, err)
	}
	if errors.As(err, &mismatchValue) {
		t.Fatalf("MismatchTypeError unexpectedly arrived as a value; the pointer branch in sanitizeDecodeError is then dead")
	}
	if got := sanitizeDecodeError(err); !strings.HasPrefix(got.Error(), "json type mismatch at offset ") {
		t.Fatalf("pointer MismatchTypeError fell through unsanitized: %v", got)
	}
}

// TestSanitizeDecodeErrorPassthrough keeps non-JSON errors (which carry no
// body) byte-for-byte: the truncated-body wrap and io.EOF must survive
// unchanged because the caller's EOF handling and messages depend on them.
func TestSanitizeDecodeErrorPassthrough(t *testing.T) {
	if got := sanitizeDecodeError(io.EOF); got != error(io.EOF) {
		t.Fatalf("io.EOF must pass through unchanged, got %v", got)
	}
	truncated := fmt.Errorf("truncated request body: %w", io.EOF)
	if got := sanitizeDecodeError(truncated); got.Error() != truncated.Error() {
		t.Fatalf("wrapped truncated-body error must pass through unchanged, got %v", got)
	}
	if got := sanitizeDecodeError(nil); got != nil {
		t.Fatalf("nil must stay nil, got %v", got)
	}
}
