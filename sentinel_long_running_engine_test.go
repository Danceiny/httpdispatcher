package httpdispatcher

import (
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

// TestSentinel_LongRunningStability 测试长时间运行的稳定性（检查性能衰减）
func TestSentinel_LongRunningStability(t *testing.T) {
	if !sentinelStressEnabled(t) {
		t.Skip("Skipping multi-minute sentinel stability test; set SENTINEL_STRESS=1 to enable")
	}

	// 初始化 Sentinel
	err := api.InitDefault()
	require.NoError(t, err)

	clearSentinelFlowRulesForTest(t)

	resourceName := ResourceNameDefault
	threshold := 300.0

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

	// 测试多个时间窗口的稳定性
	const numWindows = 10
	const windowDuration = 30 * time.Second
	const targetQPS = 350

	var windowQPS []float64
	var windowLatencies [][]time.Duration

	for window := 0; window < numWindows; window++ {
		var (
			successCount int64
			latencies    []time.Duration
			latenciesMu  sync.Mutex
			wg           sync.WaitGroup
		)

		windowStart := time.Now()
		windowEnd := windowStart.Add(windowDuration)
		interval := time.Second / targetQPS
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

						reqStart := time.Now()
						req := httptest.NewRequest(http.MethodGet, "/test", nil)
						w := httptest.NewRecorder()
						ctx := &Context{
							Request:  req,
							Response: w,
							Start:    reqStart,
						}

						_ = middleware(ctx)
						latency := time.Since(reqStart)

						latenciesMu.Lock()
						latencies = append(latencies, latency)
						latenciesMu.Unlock()

						atomic.AddInt64(&successCount, 1)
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
		windowQPS = append(windowQPS, actualQPS)
		windowLatencies = append(windowLatencies, latencies)

		t.Logf("Window %d: QPS=%.2f, latency_count=%d", window+1, actualQPS, len(latencies))
	}

	// 计算 QPS 稳定性
	var sum, sumSq float64
	for _, qps := range windowQPS {
		sum += qps
		sumSq += qps * qps
	}
	mean := sum / float64(len(windowQPS))
	variance := (sumSq / float64(len(windowQPS))) - (mean * mean)
	stdDev := variance
	if variance > 0 {
		for _, qps := range windowQPS {
			stdDev += (qps - mean) * (qps - mean)
		}
		stdDev = stdDev / float64(len(windowQPS))
	}
	cv := stdDev / mean // 变异系数

	t.Logf("QPS stability: mean=%.2f, CV=%.4f", mean, cv)

	// 验证稳定性：变异系数应该小于 0.1
	assert.Less(t, cv, 0.1, "QPS should be stable (CV < 0.1)")

	// 验证没有性能衰减：最后一个窗口的 QPS 应该接近第一个窗口
	firstQPS := windowQPS[0]
	lastQPS := windowQPS[len(windowQPS)-1]
	decayRatio := lastQPS / firstQPS

	t.Logf("Performance decay: first=%.2f, last=%.2f, ratio=%.4f", firstQPS, lastQPS, decayRatio)
	assert.Greater(t, decayRatio, 0.95, "Performance should not decay significantly (last/first > 0.95)")
}
