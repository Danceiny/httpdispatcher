package httpdispatcher

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

// hotel-be#35355：/internal/* 的错误状态码必须经 kit 的 Describe 读 HTTP 状态。
//
// 宿主的 bizerr 把 HTTP 状态放在 HTTPCode() int32 上；旧的 writeInternalError
// 只探 `StatusCode() int`——签名对不上（int32），即便对上读到的也是业务码
// （hotel bizerr 的 StatusCode() 是 100000xxx 形状），于是解码失败这类以 400
// raise 的错误恒答 500。UAT 实证（2026-11-15，build 95d17706e）：POST
// /internal/bi/log/loadRecordingForReplay {"logID":{}} → HTTP 500，而引擎在
// internal_dispatch_codec.go 是按 http.StatusBadRequest raise 的。
//
// 三条钉子：kit Describe 的 HTTPStatus 被采用（正控）；业务码形状的值不得变成
// HTTP 状态（守卫）；既有 StatusCode() int 形状的合法值仍被采用（回归）。

// statusKit 覆写 Describe：认 sentinel，或认 describeProbe 探针（供优先级测试
// 构造「Describe 与 int StatusCode 双形状」的错误），其余交给内建 kit。
type statusKit struct {
	builtinErrors
	sentinel  error
	httpStatu int
}

type describeProbe interface {
	describeStatus() int
}

func (k statusKit) Describe(err error) (Failure, bool) {
	if errors.Is(err, k.sentinel) {
		return Failure{HTTPStatus: k.httpStatu, Err: err}, true
	}
	if p, ok := err.(describeProbe); ok {
		return Failure{HTTPStatus: p.describeStatus(), Err: err}, true
	}
	return k.builtinErrors.Describe(err)
}

type bizCodeShapeErr struct{ code int }

func (e bizCodeShapeErr) Error() string   { return "biz code shape" }
func (e bizCodeShapeErr) StatusCode() int { return e.code }

type intStatusErr struct{ status int }

func (e intStatusErr) Error() string   { return "int status shape" }
func (e intStatusErr) StatusCode() int { return e.status }

func TestWriteInternalErrorHonorsKitHTTPStatus(t *testing.T) {
	sentinel := errors.New("internal: decode param string: json type mismatch at offset 0")
	old := hk.Errors
	hk.Errors = statusKit{sentinel: sentinel, httpStatu: 400}
	defer func() { hk.Errors = old }()

	rr := httptest.NewRecorder()
	writeInternalError(rr, sentinel)
	if rr.Code != 400 {
		t.Fatalf("kit Describe says 400, internal answer = %d", rr.Code)
	}
	// 信封形状不动：{"error": "..."}（common/mssvc 消费方契约）。
	if !strings.Contains(rr.Body.String(), `"error"`) || !strings.Contains(rr.Body.String(), "decode param") {
		t.Fatalf("envelope shape changed: %q", rr.Body.String())
	}
}

// hotel 的业务信号错（ARIChangedErr / CreditLimitErr）HTTP 码是 200：错误路径
// 绝不能答 2xx，否则 mssvc 把 {"error":...} 按 {code,msg,data} 解码出零值成功、
// 吞掉故障。
func TestWriteInternalErrorNeverAnswersSuccessOnDescribe(t *testing.T) {
	sentinel := errors.New("ari changed")
	old := hk.Errors
	hk.Errors = statusKit{sentinel: sentinel, httpStatu: 200}
	defer func() { hk.Errors = old }()

	rr := httptest.NewRecorder()
	writeInternalError(rr, sentinel)
	if rr.Code != 500 {
		t.Fatalf("Describe status 200 must stay 500 on the error path, got %d", rr.Code)
	}
}

func TestWriteInternalErrorGuardsBusinessCodeShapes(t *testing.T) {
	old := hk.Errors
	hk.Errors = nil // 内建 kit 不认识这个错误 → Describe 不 ok
	defer func() { hk.Errors = old }()

	rr := httptest.NewRecorder()
	writeInternalError(rr, bizCodeShapeErr{code: 100000400})
	if rr.Code != 500 {
		t.Fatalf("business-code-shaped StatusCode() must not become HTTP status, got %d", rr.Code)
	}
}

func TestWriteInternalErrorKeepsIntStatusFallback(t *testing.T) {
	old := hk.Errors
	hk.Errors = nil
	defer func() { hk.Errors = old }()

	for _, tc := range []struct {
		status int
		want   int
	}{{99, 500}, {100, 500}, {399, 500}, {400, 400}, {418, 418}, {599, 599}, {600, 500}, {100000400, 500}, {42, 500}, {999, 500}} {
		rr := httptest.NewRecorder()
		writeInternalError(rr, intStatusErr{status: tc.status})
		if rr.Code != tc.want {
			t.Fatalf("StatusCode()=%d: want %d got %d", tc.status, tc.want, rr.Code)
		}
	}
}

// dualShapeErr 同时实现 Describe 探针与 int 形状的 StatusCode()：构造
// 「kit 认识 + 带 int 状态」的双形状错误钉优先级链（生产里 bizerr 不带
// StatusCode() int，这个形状只存在于测试）。
type dualShapeErr struct {
	describe int
	code     int
}

func (e dualShapeErr) Error() string       { return "dual shape" }
func (e dualShapeErr) describeStatus() int { return e.describe }
func (e dualShapeErr) StatusCode() int     { return e.code }

// 优先级链：Describe 给出合法失败状态时压过 int 形状的 StatusCode()；Describe
// 给出非法状态（2xx 信号错 / 越界）时落到合法的 int fallback。
func TestWriteInternalErrorDescribeOverIntFallbackPriority(t *testing.T) {
	old := hk.Errors
	defer func() { hk.Errors = old }()

	for _, tc := range []struct {
		describeStatus int
		intStatus      int
		want           int
	}{{400, 418, 400}, {500, 400, 500}, {200, 418, 418}, {600, 418, 418}, {200, 100000400, 500}, {600, 99, 500}} {
		hk.Errors = statusKit{}
		writeErr := dualShapeErr{describe: tc.describeStatus, code: tc.intStatus}
		rr := httptest.NewRecorder()
		writeInternalError(rr, writeErr)
		if rr.Code != tc.want {
			t.Fatalf("Describe=%d int=%d: want %d got %d", tc.describeStatus, tc.intStatus, tc.want, rr.Code)
		}
	}
}
