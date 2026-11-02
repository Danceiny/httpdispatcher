package httpdispatcher

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// 请求体不该被回显进日志（hotel-be#34980）
//
// 引擎算缓存键时把完整的序列化请求体打进 info 日志，而请求体是业务原文：
// 邮件正文里的一次性验证码与重置令牌、操作者身份都在里面。落进日志等于凭据
// 进了长期留存的磁盘，而这行日志对排障的价值只在「多长」与「哈希是多少」。
//
// 这条测试锁两件事：请求体原文不得出现在日志里；service、序列化长度与哈希值
// 仍留在原处，否则这条日志就没法和同一个请求对上了。

// logProbeRequest 是请求体形状的探针：字段与真实邮件 intake 的请求体同形
// （subject 与 textBody），字段值里带着合成的一次性凭据。
type logProbeRequest struct {
	Subject  string `json:"subject"`
	TextBody string `json:"textBody"`
}

func TestGenerateRequestHashDoesNotEchoRequestBody(t *testing.T) {
	// 合成的一次性凭据形状：6 位数字，与 UAT 实测到的验证码与重置令牌同形。
	// 这里不写真实值进仓库。
	const secret = "000111"

	var logged []string
	prev := lg
	t.Cleanup(func() { lg = prev })
	SetLogger(Logger{
		Infoc: func(ctx context.Context, format string, args ...any) {
			logged = append(logged, fmt.Sprintf(format, args...))
		},
	})

	req := &logProbeRequest{
		Subject:  "Your Verification Code",
		TextBody: "Your verification code is: " + secret + ". It expires in 5 minutes.",
	}

	dispatcher := &ServiceDispatcher{}
	hash, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}
	if hash == "" {
		t.Fatal("hash 不应为空")
	}

	joined := strings.Join(logged, "\n")
	if joined == "" {
		t.Fatal("generateRequestHash 应当写出一行日志")
	}
	if strings.Contains(joined, secret) {
		t.Fatalf("请求体原文不得出现在日志里：%s", joined)
	}
	if strings.Contains(joined, "textBody") {
		t.Fatalf("请求体字段不得出现在日志里：%s", joined)
	}
	for _, want := range []string{"serialized_len=", "hash="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %s 以便定位同一个请求：%s", want, joined)
		}
	}
}
