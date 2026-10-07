package httpdispatcher

import "net/http"

// StreamingOutput allows services to take over the ResponseWriter for streaming responses (e.g. SSE).
// Implementing this interface bypasses the default JSON marshaling in OkJson.
type StreamingOutput interface {
	// Stream executes the streaming logic.
	// It should handle setting headers (e.g. Content-Type: text/event-stream) and flushing data.
	// It returns an error if the streaming process encounters a failure, which will be logged by the middleware.
	Stream(w http.ResponseWriter) error

	// GetLogData returns a structured object (e.g. summary or full event log) to be recorded in HBLog.
	// This ensures that even though the body is streamed, we retain observability.
	GetLogData() interface{}
}
