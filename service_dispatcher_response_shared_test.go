package httpdispatcher

import (
	"fmt"
	"net/http"
)

type strictResponseWriter struct {
	http.ResponseWriter
	writeHeaderCalls int
}

func (w *strictResponseWriter) WriteHeader(status int) {
	w.writeHeaderCalls++
	if w.writeHeaderCalls > 1 {
		panic(fmt.Sprintf("response WriteHeader called %d times", w.writeHeaderCalls))
	}
	w.ResponseWriter.WriteHeader(status)
}
