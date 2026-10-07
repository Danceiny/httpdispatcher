package httpdispatcher

import "context"

type parseArgsTraceReq struct {
	Name string `json:"name"`
}

type parseArgsTraceService struct{}

func (s *parseArgsTraceService) Handle(ctx context.Context, req *parseArgsTraceReq) (string, error) {
	return "ok", nil
}

type parseArgsBodyLimitedReq struct {
	Name string `json:"name"`
}

func (*parseArgsBodyLimitedReq) MaxRequestBodyBytes() int64 { return 24 }

type parseArgsBodyLimitedService struct{}

func (*parseArgsBodyLimitedService) Handle(ctx context.Context, req *parseArgsBodyLimitedReq) (string, error) {
	return "ok", nil
}
