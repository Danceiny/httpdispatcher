package httpdispatcher

// ResponseStatus is the code and message every JSON response starts with. It is
// hotel/common/httphelper.BaseResp as the dispatcher writes it; the field names
// and order are what clients parse.
type ResponseStatus struct {
	Code int64  `json:"code"`
	Msg  string `json:"msg"`
}

// ResponseEnvelope is a status followed by the endpoint's data:
// {"code":0,"msg":"","data":...}. It is hotel/common/httphelper.Response.
type ResponseEnvelope struct {
	ResponseStatus
	Data interface{} `json:"data"`
}
