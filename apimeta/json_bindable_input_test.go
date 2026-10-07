package apimeta

import (
	"context"
	"mime/multipart"
	"reflect"
	"testing"
)

// 用本地形状替身而不是 cron.Manager / types.ID 真身：apimeta 的测试不能反过来
// 依赖业务包（import cycle）。
type opaqueManager struct {
	jobs    map[string]string
	running map[string]struct{}
}

type exportedDTO struct {
	Name string  `json:"name"`
	Age  int     `json:"age"`
	Hide string  `json:"-"`
	Inner *exportedDTO
}

type opaqueRuntime struct {
	mu    chan struct{} //nolint:structcheck // shape only
	inner map[string]string
}

func (opaqueRuntime) method() {}

type unexportedShape struct {
	inner map[string]string
}

// headerCarrier 模仿 dms protocol 的空体契约：嵌入导出的 RequestHeader，
// 字段 json:"-" —— 头部通道承接，是合法请求形状。
type headerCarrier struct {
	RequestHeader
}

type RequestHeader struct {
	TraceID string `json:"traceId"`
}

type emptyReq struct{}

type callbackBundle struct {
	CheckA func(ctx context.Context) bool
	CheckB func(ctx context.Context) bool
}

// sealedIngress 模仿 BookingCopilotIngressTurn：字段全部 json:"-"，
// 由自定义 UnmarshalJSON 承接解码——这是显式 JSON 契约，不得误判为 opaque。
type sealedIngress struct {
	Variant *exportedDTO `json:"-"`
}

func (s *sealedIngress) UnmarshalJSON(payload []byte) error { return nil }

// multipartUpload 模仿 UploadBrandAssetReq：字段全部 json:"-"，走
// DecodeMultipartRequest 表单绑定——合法传输通道，不得误判为 opaque。
type multipartUpload struct {
	FileReader interface{ Read([]byte) (int, error) } `json:"-"`
}

func (m *multipartUpload) MaxRequestBodyBytes() int64 { return 1 << 20 }

func (m *multipartUpload) DecodeMultipartRequest(_ *multipart.Reader) error { return nil }

func TestIsRequestBindableInput(t *testing.T) {
	cases := []struct {
		name string
		typ  reflect.Type
		want bool
	}{
		{"protocol dto", reflect.TypeOf(&exportedDTO{}), true},
		{"value struct", reflect.TypeOf(exportedDTO{}), true},
		{"empty request dto", reflect.TypeOf(emptyReq{}), true},
		{"sealed custom unmarshaler", reflect.TypeOf(&sealedIngress{}), true},
		{"multipart upload dto", reflect.TypeOf(&multipartUpload{}), true},
		{"callback-only bundle", reflect.TypeOf(callbackBundle{}), false},
		{"string", reflect.TypeOf(""), true},
		{"slice of dto", reflect.TypeOf([]*exportedDTO{}), true},
		{"map of dto", reflect.TypeOf(map[string]*exportedDTO{}), true},
		{"map of any", reflect.TypeOf(map[string]interface{}{}), true},
		{"int-keyed map", reflect.TypeOf(map[int]string{}), false},
		{"header-carrier dto", reflect.TypeOf(&headerCarrier{}), true},
		{"context", reflect.TypeOf((*context.Context)(nil)).Elem(), false},
		{"local interface", reflect.TypeOf((*error)(nil)).Elem(), false},
		{"func", reflect.TypeOf(func(ctx context.Context, id int64) error { return nil }), false},
		{"chan", reflect.TypeOf(make(chan int)), false},
		{"opaque runtime struct", reflect.TypeOf(opaqueRuntime{}), false},
		{"cron-manager-shaped opaque", reflect.TypeOf(&opaqueManager{}), false},
		{"pointer to opaque", reflect.TypeOf(&unexportedShape{}), false},
	}
	for _, tc := range cases {
		if got := IsRequestBindableInput(tc.typ); got != tc.want {
			t.Errorf("%s: IsRequestBindableInput(%s) = %v, want %v", tc.name, tc.typ, got, tc.want)
		}
	}
}

// 路由方法以 receiver 打头的 reflect.Method 形态出现：context.Context 注入、
// 其余实参从 JSON body 解码。门禁与参数编解码必须同轨，否则要么放过 wiring
// 方法、要么误杀标准 (ctx, *Req) 路由。
func TestFirstUnbindableParam(t *testing.T) {
	fixture := &routeFixture{}
	typ := reflect.TypeOf(fixture)
	find := func(name string) reflect.Method {
		m, ok := typ.MethodByName(name)
		if !ok {
			t.Fatalf("method %s not found", name)
		}
		return m
	}

	if got := FirstUnbindableParam(find("StandardRoute")); got != nil {
		t.Errorf("StandardRoute: %v must not be refused (ctx injected, dto body)", got)
	}
	if got := FirstUnbindableParam(find("CtxOnly")); got != nil {
		t.Errorf("CtxOnly: %v must not be refused", got)
	}
	if got := FirstUnbindableParam(find("NoParams")); got != nil {
		t.Errorf("NoParams: %v must not be refused", got)
	}
	if got := FirstUnbindableParam(find("WiringManager")); got == nil {
		t.Error("WiringManager: opaque manager input must be refused")
	}
	if got := FirstUnbindableParam(find("WiringCallback")); got == nil {
		t.Error("WiringCallback: func input must be refused")
	}
	if got := FirstUnbindableParam(find("WiringInterface")); got == nil {
		t.Error("WiringInterface: interface input must be refused")
	}
}

type routeFixture struct{}

func (f *routeFixture) StandardRoute(ctx context.Context, req *exportedDTO) (*exportedDTO, error) {
	return req, nil
}

func (f *routeFixture) CtxOnly(ctx context.Context) error { return nil }

func (f *routeFixture) NoParams() error { return nil }

func (f *routeFixture) WiringManager(mgr *opaqueManager) error { return nil }

func (f *routeFixture) WiringCallback(fn func(ctx context.Context) error) {}

func (f *routeFixture) WiringInterface(l LoaderAlias) {}

type LoaderAlias interface{ Load() }
