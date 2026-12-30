package httpdispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeInternalError 从 encoding/json 收敛到 utils.ToJSONBytesE（02-04）。
// 本文件对照收敛前的 std 输出：状态码、Content-Type、行尾换行、以及逐字节响应体。

type statusErr struct {
	code int
	msg  string
}

func (s statusErr) Error() string { return s.msg }

func (s statusErr) StatusCode() int { return s.code }

// referenceBody 是收敛前的实现原样照抄：json.NewEncoder(w).Encode(map[string]string{...})。
func referenceBody(t *testing.T, err error) []byte {
	t.Helper()
	buf := &copyWriter{}
	_ = json.NewEncoder(buf).Encode(map[string]string{"error": err.Error()})
	return buf.b
}

type copyWriter struct{ b []byte }

func (c *copyWriter) Write(p []byte) (int, error) {
	c.b = append(c.b, p...)
	return len(p), nil
}

func internalErrors() []error {
	return []error{
		errors.New("boom"),
		fmt.Errorf("wrapped: %w", errors.New("upstream said no")),
		statusErr{code: http.StatusBadRequest, msg: "invalid argument"},
		statusErr{code: http.StatusNotFound, msg: `quote " and backslash \ and tab` + "\t"},
		statusErr{code: http.StatusConflict, msg: "multi\nline with \"quote\" and \ttab"},
		statusErr{code: http.StatusInternalServerError, msg: ""},
	}
}

func TestWriteInternalErrorBytesMatchStdEncoder(t *testing.T) {
	for _, err := range internalErrors() {
		rec := httptest.NewRecorder()
		writeInternalError(rec, err)

		want := referenceBody(t, err)
		got := rec.Body.Bytes()
		wantStatus := http.StatusInternalServerError
		if he, ok := err.(interface{ StatusCode() int }); ok {
			wantStatus = he.StatusCode()
		}

		assert.Equal(t, wantStatus, rec.Code, "状态码变了: %v", err)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		assert.Equal(t, string(want), string(got), "响应体字节变了: %v", err)
		assert.True(t, len(got) > 0 && got[len(got)-1] == '\n', "Encoder 的行尾换行必须保留: %q", string(got))
	}
}

// TestWriteInternalErrorShapeDecodesToSingleErrorKey 与实现无关地钉住对外契约：
// 响应只有一个 key `error`，值等于 err.Error()。
func TestWriteInternalErrorShapeDecodesToSingleErrorKey(t *testing.T) {
	for _, err := range internalErrors() {
		rec := httptest.NewRecorder()
		writeInternalError(rec, err)

		var decoded map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded), "响应体必须是合法 JSON: %q", rec.Body.String())
		require.Len(t, decoded, 1)
		assert.Equal(t, err.Error(), decoded["error"])
	}
}

// TestWriteInternalErrorHTMLEscapingDivergesButDecodesTheSame 显式登记本批次唯一的
// 字节差异（第 2 条）：encoding/json 转义 & < >，common/utils(sonic) 不转义。
// 消费方 common/mssvc 把响应体原文塞进错误串（会 TrimSpace），不比对字节 → 解码等价即可。
func TestWriteInternalErrorHTMLEscapingDivergesButDecodesTheSame(t *testing.T) {
	msg := `a<b>c&d"e`
	err := statusErr{code: http.StatusTeapot, msg: msg}

	rec := httptest.NewRecorder()
	writeInternalError(rec, err)
	got := rec.Body.Bytes()
	want := referenceBody(t, err)

	assert.NotEqual(t, string(want), string(got), "含 HTML 敏感字符时字节必然不同（std 转义、utils 不转义）")
	assert.NotContains(t, string(got), `\u003c`, "收敛后不应再出现 std 的 \\u003c 转义")

	var gotDecoded, wantDecoded map[string]string
	require.NoError(t, json.Unmarshal(got, &gotDecoded))
	require.NoError(t, json.Unmarshal(want, &wantDecoded))
	assert.Equal(t, wantDecoded, gotDecoded, "两侧解码后必须等价")
	assert.Equal(t, msg, gotDecoded["error"])
}

// TestWriteInternalErrorFeedsMSSVCErrorText 端到端一点：mssvc 的 4xx/5xx 错误串
// 会内嵌响应体原文，确认收敛后的响应体仍是那行 JSON（去掉换行后）。
func TestWriteInternalErrorFeedsMSSVCErrorText(t *testing.T) {
	err := statusErr{code: http.StatusBadGateway, msg: "supplier unavailable"}
	rec := httptest.NewRecorder()
	writeInternalError(rec, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeInternalError(w, err)
	}))
	t.Cleanup(srv.Close)

	resp, httpErr := http.Get(srv.URL) //nolint:noctx // 测试内一次性请求
	require.NoError(t, httpErr)
	defer func() { _ = resp.Body.Close() }()

	buf, readErr := io.ReadAll(resp.Body)
	require.NoError(t, readErr)
	assert.Equal(t, "{\"error\":\"supplier unavailable\"}\n", string(buf), "线上响应体逐字节保持（含行尾换行）")
	assert.Equal(t, `{"error":"supplier unavailable"}`, strings.TrimSpace(string(buf)))
}
