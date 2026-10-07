package httpdispatcher

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Danceiny/sentinel-golang/api"
	"github.com/Danceiny/sentinel-golang/core/flow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSentinel_AddQuotaHeaders 测试 addQuotaHeaders 方法
func TestSentinel_AddQuotaHeaders(t *testing.T) {
	// 初始化 Sentinel
	err := api.InitDefault()
	require.NoError(t, err)

	clearSentinelFlowRulesForTest(t)

	resourceName := ResourceNameDefault
	threshold := 100.0
	statIntervalMs := 5000

	rule := &flow.Rule{
		Resource:               resourceName,
		TokenCalculateStrategy: flow.Direct,
		ControlBehavior:        flow.Reject,
		Threshold:              threshold,
		StatIntervalInMs:       uint32(statIntervalMs),
	}

	_, err = flow.LoadRules([]*flow.Rule{rule})
	require.NoError(t, err)
	defer clearSentinelFlowRulesForTest(t)

	dispatcher := NewServiceDispatcherBuilder()
	dispatcher, err = dispatcher.Build()
	require.NoError(t, err)

	// 测试被限流的情况
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	ctx := &Context{
		Request:  req,
		Response: w,
		Start:    time.Now(),
	}

	dispatcher.addQuotaHeaders(ctx, resourceName, true)

	// 验证响应头
	assert.Equal(t, "100", w.Header().Get("X-Quota-Limit"))
	assert.Equal(t, "5", w.Header().Get("X-Quota-Window"))
	assert.Equal(t, resourceName, w.Header().Get("X-Quota-Resource"))
	assert.Equal(t, "true", w.Header().Get("X-Quota-Blocked"))
	assert.Equal(t, "5", w.Header().Get("X-Quota-Retry-After"))

	// 测试未限流的情况
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	w2 := httptest.NewRecorder()
	ctx2 := &Context{
		Request:  req2,
		Response: w2,
		Start:    time.Now(),
	}

	dispatcher.addQuotaHeaders(ctx2, resourceName, false)

	assert.Equal(t, "100", w2.Header().Get("X-Quota-Limit"))
	assert.Equal(t, "5", w2.Header().Get("X-Quota-Window"))
	assert.Equal(t, resourceName, w2.Header().Get("X-Quota-Resource"))
	assert.Equal(t, "false", w2.Header().Get("X-Quota-Blocked"))
}
