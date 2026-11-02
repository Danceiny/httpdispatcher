package httpdispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
)

// jsonParseReasonForLog 说清「这段 JSON 为什么坏」，但不带原文。
//
// sonic 的原生解析错误把出错位置附近的源码带在错误消息里（"Syntax error at
// index 1: invalid literal(true/false/null)\n\n\t<body 片段>\n\t.^\n"），
// 而 encoding/json 的语法错误只带原因与偏移。缓存路径上被解析的正是响应正文，
// 所以直接把错误打出来等于把正文又写回日志——那条分支是 ERROR 级，错误会被
// 送进 Sentry 与 GitHub（common/log/helper_sentry.go 只上报 Error/Fatal），
// 正文因此离开宿主。
//
// 这里用标准库再解析一次，换一句不含源码的原因：原因与位置都还在，排障不丢，
// 正文不进日志。标准库的语法错误消息永远不含被解析的文档。
//
// 代价是错误路径上多一次解析：两个解析器都在语法错误处停下，代价与第一次解析
// 同量级，而这条路径只在响应体不是 JSON 时才走。
func jsonParseReasonForLog(body string) string {
	var parsed interface{}
	err := json.Unmarshal([]byte(body), &parsed)
	if err == nil {
		// sonic 判它不是 JSON，标准库却收下了：不猜原因，只说事实。
		return "accepted by encoding/json"
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return fmt.Sprintf("%s (at offset %d)", syntaxErr.Error(), syntaxErr.Offset)
	}
	return err.Error()
}
