package httpdispatcher

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
)

// MultipartRequestDecoder explicitly opts a typed endpoint into multipart-only
// decoding. The endpoint owns field names; the dispatcher owns the complete
// body limit and excludes binary request data from HBLog.
type MultipartRequestDecoder interface {
	RequestBodyLimiter
	DecodeMultipartRequest(*multipart.Reader) error
}

func methodAcceptsMultipart(method reflect.Value) bool {
	if !method.IsValid() || method.Type().NumIn() < 2 {
		return false
	}
	t := method.Type().In(1)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	_, ok := reflect.New(t).Interface().(MultipartRequestDecoder)
	return ok
}

func decodeMultipartRequest(c *Context, target MultipartRequestDecoder) error {
	r := c.Request
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		return multipartRequestError(http.StatusBadRequest, "multipart upload requires POST or PUT")
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return multipartRequestError(http.StatusBadRequest, "multipart/form-data is required")
	}
	limit := target.MaxRequestBodyBytes()
	if limit <= 0 {
		return multipartRequestError(http.StatusBadRequest, "multipart body limit is not configured")
	}
	if r.ContentLength > limit {
		drainRequestBodyForEnvelope(r.Body, r.ContentLength)
		return multipartRequestError(http.StatusRequestEntityTooLarge, "multipart request is too large")
	}
	originalBody := r.Body
	r.Body = http.MaxBytesReader(c.Response, originalBody, limit)
	reader, err := r.MultipartReader()
	if err != nil {
		return multipartRequestError(http.StatusBadRequest, "invalid multipart boundary")
	}
	if err = target.DecodeMultipartRequest(reader); err == nil {
		// Multipart may stop at the final boundary before the HTTP body ends. Count
		// an epilogue too, including requests with unknown/chunked Content-Length.
		_, err = io.Copy(io.Discard, r.Body)
	}
	if err != nil {
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			// The MaxBytesReader wrapper stops yielding once tripped, so drain the
			// untouched original body; roughly `limit` bytes were already consumed.
			remaining := int64(-1)
			if r.ContentLength > 0 {
				remaining = r.ContentLength - limit
			}
			drainRequestBodyForEnvelope(originalBody, remaining)
			return multipartRequestError(http.StatusRequestEntityTooLarge, "multipart request is too large")
		}
		// Parser errors may quote arbitrary body bytes. Do not put them in either
		// a public response or HBLog; the failure still aborts handler invocation.
		return multipartRequestError(http.StatusBadRequest, "invalid multipart upload")
	}
	return nil
}

// maxOversizeDrainBytes bounds how many body bytes a rejected request may have
// drained so the client can finish sending before the error envelope is
// written. Oversize payloads beyond this bound fail fast and accept the
// connection-reset race (an attacker has no use for the envelope).
const maxOversizeDrainBytes = 32 << 20

// drainRequestBodyForEnvelope reads and discards the remaining request body on
// the over-limit rejection path (#32059 AC1). Writing the 413 envelope while
// the client is still streaming the body makes the server close the connection
// early; the in-flight upload then often dies on a TCP reset before the client
// reads the response, which surfaces to browsers as a network error with no
// HTTP envelope at all. Draining (nginx lingering-close semantics) lets the
// client finish sending so the standard bizerr envelope is delivered. Draining
// is bounded: remaining is the declared byte count still in flight when known
// (-1 for chunked bodies); beyond maxOversizeDrainBytes nothing is drained.
// remaining <= 0 with a known length means nothing is left to drain.
func drainRequestBodyForEnvelope(body io.Reader, remaining int64) {
	if body == nil {
		return
	}
	if remaining == 0 {
		return
	}
	if remaining < 0 {
		_, _ = io.Copy(io.Discard, io.LimitReader(body, maxOversizeDrainBytes))
		return
	}
	if remaining > maxOversizeDrainBytes {
		return
	}
	_, _ = io.CopyN(io.Discard, body, remaining)
}

func multipartRequestError(status int, message string) error {
	return raiseStatus(KindParam, message, status)
}
