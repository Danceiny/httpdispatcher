package httpdispatcher

import (
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Danceiny/sentinel-golang/api"
	"github.com/Danceiny/sentinel-golang/core/flow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSentinel_ThroughputStability 测试吞吐量稳定性（无性能衰减）
func TestSentinel_ThroughputStability(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping throughput stability test in short mode")
	}

	// 初始化 Sentinel
	err := api.InitDefault()
	require.NoError(t, err)

	clearSentinelFlowRulesForTest(t)

	resourceName := ResourceNameDefault
	threshold := 500.0
	rule := &flow.Rule{
		Resource:               resourceName,
		TokenCalculateStrategy: flow.Direct,
		ControlBehavior:        flow.Reject,
		Threshold:              threshold,
		StatIntervalInMs:       1000,
	}

	_, err = flow.LoadRules([]*flow.Rule{rule})
	require.NoError(t, err)
	defer clearSentinelFlowRulesForTest(t)

	dispatcher := NewServiceDispatcherBuilder()
	dispatcher, err = dispatcher.Build()
	require.NoError(t, err)

	handler := func(c *Context) error {
		c.Response.WriteHeader(http.StatusOK)
		return nil
	}

	middleware := dispatcher.sentinelAPIGatewayMiddleware(handler)

	// 测试多个时间窗口的稳定性。
	// 第一个窗口容易受到 sentinel 冷启动/首次调度抖动影响，作为 warmup，不计入稳定性断言。
	const warmupWindows = 1
	const measuredWindows = 5
	const numWindows = warmupWindows + measuredWindows
	const windowDuration = 2 * time.Second
	const targetQPS = 600 // 超过阈值

	var windowQPS []float64

	for window := 0; window < numWindows; window++ {
		var successCount int64
		windowStart := time.Now()
		windowEnd := windowStart.Add(windowDuration)
		interval := time.Second / targetQPS

		var wg sync.WaitGroup
		done := make(chan bool)

		go func() {
			defer close(done)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()

			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					if time.Now().After(windowEnd) {
						return
					}

					wg.Add(1)
					go func() {
						defer wg.Done()

						req := httptest.NewRequest(http.MethodGet, "/test", nil)
						w := httptest.NewRecorder()
						ctx := &Context{
							Request:  req,
							Response: w,
							Start:    time.Now(),
						}

						if err := middleware(ctx); err == nil {
							atomic.AddInt64(&successCount, 1)
						}
					}()
				}
			}
		}()

		time.Sleep(windowDuration + 50*time.Millisecond)
		select {
		case <-done:
			// already closed
		default:
			close(done)
		}
		wg.Wait()

		actualQPS := float64(successCount) / windowDuration.Seconds()
		if window < warmupWindows {
			t.Logf("Warmup window %d: QPS = %.2f", window+1, actualQPS)
			continue
		}

		windowQPS = append(windowQPS, actualQPS)
		t.Logf("Window %d: QPS = %.2f", window-warmupWindows+1, actualQPS)
	}

	// 计算 QPS 的变异系数（CV）来评估稳定性
	var sum, sumSq float64
	for _, qps := range windowQPS {
		sum += qps
		sumSq += qps * qps
	}
	mean := sum / float64(len(windowQPS))
	variance := (sumSq / float64(len(windowQPS))) - (mean * mean)
	if variance < 0 {
		variance = 0
	}
	stdDev := math.Sqrt(variance)
	cv := stdDev / mean // 变异系数

	t.Logf("QPS stability: mean=%.2f, CV=%.4f", mean, cv)

	// 验证稳定性：变异系数应该小于 0.1（10%）
	assert.Less(t, cv, 0.1, "QPS should be stable (CV < 0.1)")

	// 验证每个窗口的 QPS 都在合理范围内
	for i, qps := range windowQPS {
		accuracy := qps / threshold
		assert.GreaterOrEqual(t, accuracy, 0.90, "Window %d QPS should be at least 90%% of threshold", i+1)
		assert.LessOrEqual(t, accuracy, 1.10, "Window %d QPS should be at most 110%% of threshold", i+1)
	}
}

// BenchmarkSentinel_Throughput 基准测试：吞吐量性能
func BenchmarkSentinel_Throughput(b *testing.B) {
	// 初始化 Sentinel
	_ = api.InitDefault()

	clearSentinelFlowRulesForTest(b)

	resourceName := "benchmark-throughput-resource"
	rule := &flow.Rule{
		Resource:               resourceName,
		TokenCalculateStrategy: flow.Direct,
		ControlBehavior:        flow.Reject,
		Threshold:              100000, // 高阈值，避免限流
		StatIntervalInMs:       1000,
	}

	_, _ = flow.LoadRules([]*flow.Rule{rule})
	defer clearSentinelFlowRulesForTest(b)

	dispatcher := NewServiceDispatcherBuilder()
	dispatcher, _ = dispatcher.Build()

	handler := func(c *Context) error {
		c.Response.WriteHeader(http.StatusOK)
		return nil
	}

	middleware := dispatcher.sentinelAPIGatewayMiddleware(handler)

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			w := httptest.NewRecorder()
			ctx := &Context{
				Request:  req,
				Response: w,
				Start:    time.Now(),
			}
			_ = middleware(ctx)
		}
	})
}
