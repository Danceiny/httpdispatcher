package httpdispatcher

import (
	"strings"
	"testing"
)

// jsonString 序列化失败时曾把整个值写进 ERROR 日志。jsonString 也负责编码响应
// 缓存条目与逐请求的信封，所以「整个值」可能就是一段响应正文；而 ERROR 级错误
// 会被 common/log 送到 Sentry 与 GitHub（hotel-be#34987）。
func TestJSONStringFailureDoesNotLogValue(t *testing.T) {
	const canary = "CANARY-JSONX-34987"

	rec := &logRecorder{}
	rec.install(t)

	value := map[string]interface{}{
		"guestName": canary,
		"stream":    make(chan int),
	}

	if got := jsonString(value); got != "" {
		t.Fatalf("序列化失败必须返回空串，实际拿到 %q", got)
	}

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("值本身不得出现在日志里：%s", joined)
	}
	if !strings.Contains(joined, "ToJSON failed") {
		t.Fatalf("日志必须说明这次序列化失败了：%s", joined)
	}
}
