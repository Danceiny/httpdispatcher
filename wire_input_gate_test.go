package httpdispatcher

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// wiringFixture 同时带真路由与两类 wiring 方法：未标注的必须在注册处被拒
// （Validate 报告、路由不存在），标注 `@apidoc: -` 的显式豁免 (#32763 S1)。
type wiringFixture struct{}

func (wiringFixture) Name() string { return "wiringFixture" }

type wiringReq struct{}
type wiringResp struct{}

func (wiringFixture) Visible(ctx context.Context, req *wiringReq) (*wiringResp, error) {
	return &wiringResp{}, nil
}

type wiringManager struct {
	jobs map[string]string
}

func (wiringFixture) RegisterManager(mgr *wiringManager) error { return nil }

// RegisterAnnotatedManager 同型依赖，但显式豁免——豁免是登记，不是遗漏。
//
// @apidoc: -
func (wiringFixture) RegisterAnnotatedManager(mgr *wiringManager) error { return nil }

func (wiringFixture) SetCallback(fn func(ctx context.Context) error) {}

func TestRegisterServiceRefusesUnbindableInputs(t *testing.T) {
	dispatcher, err := NewServiceDispatcherBuilder().Build()
	require.NoError(t, err)

	dispatcher.RegisterService(wiringFixture{})

	apis := dispatcher.GetApiPaths()
	require.Contains(t, apis, "/api/wiringFixture/visible",
		"the ordinary route must still register")
	require.NotContains(t, apis, "/api/wiringFixture/registerManager",
		"an opaque-manager input cannot come from a request; the route must not register")
	require.NotContains(t, apis, "/api/wiringFixture/setCallback",
		"a callback input cannot come from a request; the route must not register")
	require.NotContains(t, apis, "/api/wiringFixture/registerAnnotatedManager",
		"// @apidoc: - exempts genuine wiring: no route, and no Validate problem")

	err = dispatcher.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "wiringFixture.RegisterManager is not registered")
	require.Contains(t, err.Error(), "cannot be constructed from an HTTP request")
	require.NotContains(t, err.Error(), "RegisterAnnotatedManager",
		"the exempted method must not be reported")

	for _, problem := range strings.Split(err.Error(), "\n") {
		if strings.Contains(problem, "wiringFixture.Visible") {
			t.Fatalf("the ordinary route must not be reported: %s", problem)
		}
	}
}
