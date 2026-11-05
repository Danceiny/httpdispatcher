package httpdispatcher

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// #35162 的第二处出口：/internal/* 的解码错误。
//
// 公共路径（strategy_param.go）已经在 owner 的 PR #7 里接上 sanitizeDecodeError，
// 但 internal 路径（internal_dispatch_codec.go）那两处仍把 sonic 的原始错误
// %v 进响应体。sonic 的 SyntaxError / MismatchTypeError 都带着整份请求源码
// （Src 字段），Error() 文本里嵌着出错位置附近约 32 字节的正文窗口，于是畸形
// JSON 请求的正文片段（含口令字段）原样进到 {"error": "..."}。
//
// 本文件钉住的是这两处：internal 路径的解码错误必须与公共路径同形——只有错误
// 种类与偏移，没有正文。

// internalDecodeProbeService 有一个结构体参数的方法（走 *Req 快解路径）和一个
// 基础类型参数的方法（走 primitive 参数路径），两条 internal 解码出口都覆盖到。
type internalDecodeProbeService struct{}

type internalDecodeProbeReq struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

func (s *internalDecodeProbeService) Name() string { return "internaldecodeprobe" }

func (s *internalDecodeProbeService) Handle(req *internalDecodeProbeReq) (string, error) {
	return "ok", nil
}

func (s *internalDecodeProbeService) Lookup(name string) (string, error) {
	return "found-" + name, nil
}

// internalDecodeProbeArgs 调 parseArgsInternal，让测试看到生产同一形状的错误。
func internalDecodeProbeArgs(t *testing.T, method reflect.Method, body string) error {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/internal/internaldecodeprobe/"+method.Name, strings.NewReader(body))
	ctx := &Context{Request: req, Response: httptest.NewRecorder()}
	_, err := parseArgsInternal(ctx, method)
	return err
}

// TestInternalDecodeErrorsCarryNoRequestBody 是这条缝的正控：畸形 JSON 里放一个
// 标记（当口令用），internal 路径的错误文本里不得出现它，也不得出现正文里的
// 其它片段（账号、字段名、引号）。
func TestInternalDecodeErrorsCarryNoRequestBody(t *testing.T) {
	const password = "s3cr3t-probe-35162"
	const account = "alice@corp.example"

	svcType := reflect.TypeOf(&internalDecodeProbeService{})
	structMethod, ok := svcType.MethodByName("Handle")
	if !ok {
		t.Fatal("Handle method not found")
	}
	primitiveMethod, ok := svcType.MethodByName("Lookup")
	if !ok {
		t.Fatal("Lookup method not found")
	}

	cases := []struct {
		name   string
		method reflect.Method
		body   string
	}{
		{
			// 结构体快解路径（internal_dispatch_codec.go 的 decode body 出口）
			name:   "struct fast path, trailing comma",
			method: structMethod,
			body:   `{"account":"` + account + `","password":"` + password + `",}`,
		},
		{
			// primitive 参数路径（internal_dispatch_codec.go 的 decode param 出口）
			name:   "primitive param path, trailing comma",
			method: primitiveMethod,
			body:   `{"name":"` + password + `",}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := internalDecodeProbeArgs(t, c.method, c.body)
			if err == nil {
				t.Fatal("expected a decode error")
			}
			text := err.Error()
			if strings.Contains(text, password) {
				t.Fatalf("error text still carries the password: %v", err)
			}
			if strings.Contains(text, account) {
				t.Fatalf("error text still carries the account: %v", err)
			}
			if strings.Contains(text, `"`) {
				t.Fatalf("error text still carries a fragment of the source: %v", err)
			}
			if !strings.Contains(text, "json syntax error at offset ") {
				t.Fatalf("error text is not the fixed shape: %v", err)
			}
		})
	}
}

// TestInternalDecodeErrorsMatchThePublicShape 让两条路径同形：公共路径的
// sanitizeDecodeError 与 internal 路径必须产出同一种净化文本，排障时看到的是
// 一类错误而不是两种。
//
// internal 路径带 "internal: decode body: " 前缀，那是路由语义的标识（说明这是
// internal 路由的解码失败），不是噪声，所以这里比的是前缀之后的部分。
func TestInternalDecodeErrorsMatchThePublicShape(t *testing.T) {
	svcType := reflect.TypeOf(&internalDecodeProbeService{})
	structMethod, _ := svcType.MethodByName("Handle")

	body := `{"account":"alice","password":"p",}`
	err := internalDecodeProbeArgs(t, structMethod, body)
	if err == nil {
		t.Fatal("expected a decode error")
	}

	// 同一个正文走 sonic，得到原始错误；sanitize 之后应与 internal 路径同形。
	raw := decodeErr(body)
	if raw == nil {
		t.Fatal("expected the raw decode to fail")
	}
	public := sanitizeDecodeError(raw).Error()
	internal := err.Error()
	if !strings.HasSuffix(internal, public) {
		t.Fatalf("public and internal paths disagree:\n public: %v\ninternal: %v", public, internal)
	}
	if !strings.HasPrefix(internal, "internal: decode body: ") {
		t.Fatalf("internal path lost its route prefix: %v", err)
	}
}
