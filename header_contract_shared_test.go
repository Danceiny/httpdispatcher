package httpdispatcher

import (
	"net/http"
	"net/http/httptest"
)

// OwnCorrelation is how a host might group the correlation headers: an embedded
// struct, which the dispatcher flattens as it does hotel's option structs.
type OwnCorrelation struct {
	Trace   string `json:"trace" api.header:"Trace-Id"`
	Request string `json:"request" api.header:"Request-Id"`
	Session string `json:"session" api.header:"Session-Id"`
}

// ownHeader is a host's own header struct: the Go names differ from hotel's and it
// has fields of its own. The dispatcher finds its fields by their api.header tags
// alone.
type ownHeader struct {
	OwnCorrelation
	Lang     string `json:"lang" api.header:"Language"`
	Tenant   string `json:"tenant" api.header:"X-Tenant"`
	Retries  int64  `json:"retries" api.header:"X-Retries"`
	ClientIP string `json:"clientIp" api.header:"IP"`
	Bearer   string `json:"-" api.header:"Authorization"`
	Untagged string
}

func newHeaderRequest(headers map[string]string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.RemoteAddr = "10.1.2.3:5555"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req
}

// ---- Build ----------------------------------------------------------------------

type noSessionHeader struct {
	Trace   string `api.header:"Trace-Id"`
	Request string `api.header:"Request-Id"`
}
