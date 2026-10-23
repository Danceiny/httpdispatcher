package httpdispatcher

import (
	"context"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

// uint query 字段此前走 loadStringValue 的 SetInt 分支，reflect panic → GET
// 端点 500（hotel-be#34390）。回归：uint 族（含自定义 uint64 底型）必须正常绑定。

type uintQueryFieldsReq struct {
	ArticleId uint64 `json:"articleId"`
	Count     uint   `json:"count"`
	Slot      uint32 `json:"slot"`
}

type customUint64 uint64

type customUintQueryFieldsReq struct {
	EntityId customUint64 `json:"entityId"`
}

type intQueryFieldsReq struct {
	UserID int64 `json:"userId"`
	Page   int   `json:"page"`
}

type uintQueryEchoService struct{}

func (s *uintQueryEchoService) Handle(ctx context.Context, req *uintQueryFieldsReq) (*uintQueryFieldsReq, error) {
	return req, nil
}

func TestParseQueryParamsBindsUintKinds(t *testing.T) {
	obj := &uintQueryFieldsReq{}
	query := mapToURLValues(map[string]string{"articleId": "123", "count": "7", "slot": "9"})
	if err := ParseQueryParams(query, obj); err != nil {
		t.Fatalf("ParseQueryParams: %v", err)
	}
	if obj.ArticleId != 123 {
		t.Errorf("ArticleId = %d, want 123", obj.ArticleId)
	}
	if obj.Count != 7 {
		t.Errorf("Count = %d, want 7", obj.Count)
	}
	if obj.Slot != 9 {
		t.Errorf("Slot = %d, want 9", obj.Slot)
	}
}

func TestParseQueryParamsBindsCustomUint64Kind(t *testing.T) {
	obj := &customUintQueryFieldsReq{}
	query := mapToURLValues(map[string]string{"entityId": "80897317133115459"})
	if err := ParseQueryParams(query, obj); err != nil {
		t.Fatalf("ParseQueryParams: %v", err)
	}
	if obj.EntityId != 80897317133115459 {
		t.Errorf("EntityId = %d, want 80897317133115459", obj.EntityId)
	}
}

// 未传的 uint 字段保持零值；显式传值不受影响（防御 SetUint 分支误伤缺省路径）。
func TestParseQueryParamsUintZeroValueKept(t *testing.T) {
	obj := &uintQueryFieldsReq{}
	if err := ParseQueryParams(mapToURLValues(map[string]string{"count": "3"}), obj); err != nil {
		t.Fatalf("ParseQueryParams: %v", err)
	}
	if obj.ArticleId != 0 || obj.Count != 3 || obj.Slot != 0 {
		t.Errorf("unexpected binding: %+v", obj)
	}
}

func TestParseQueryParamsIntKindsUnchanged(t *testing.T) {
	obj := &intQueryFieldsReq{}
	if err := ParseQueryParams(mapToURLValues(map[string]string{"userId": "-5", "page": "2"}), obj); err != nil {
		t.Fatalf("ParseQueryParams: %v", err)
	}
	if obj.UserID != -5 || obj.Page != 2 {
		t.Errorf("unexpected binding: %+v", obj)
	}
}

// 端到端：GET 请求带 uint64 query 字段走 strategy_param 全路径不再 panic。
func TestGETWithUintFieldDoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("GET with uint64 query field panicked: %v", r)
		}
	}()
	req := httptest.NewRequest("GET", "/test?articleId=42", nil)
	dispatcher := &ServiceDispatcher{}
	got, err := dispatcher.testParseParamByName(req, reflect.TypeOf(uint64(0)), "articleId")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Uint() != 42 {
		t.Errorf("articleId = %d, want 42", got.Uint())
	}
}

func TestSetValueFromInterfaceUintKinds(t *testing.T) {
	tests := []struct {
		name    string
		value   interface{}
		want    uint64
		wantErr bool
	}{
		{name: "int", value: 7, want: 7},
		{name: "int64", value: int64(9), want: 9},
		{name: "uint64", value: uint64(11), want: 11},
		{name: "float64", value: float64(13), want: 13},
		{name: "string", value: "17", want: 17},
		{name: "negative_int", value: -1, wantErr: true},
		{name: "garbage_string", value: "abc", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out uint64Field
			dispatcher := &ServiceDispatcher{}
			err := dispatcher.setValueFromInterface(reflect.ValueOf(&out.ID).Elem(), tt.value)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got nil (value %v)", tt.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("setValueFromInterface: %v", err)
			}
			if uint64(out.ID) != tt.want {
				t.Errorf("ID = %d, want %d", out.ID, tt.want)
			}
		})
	}
}

type uint64Field struct {
	ID uint64
}

func mapToURLValues(m map[string]string) url.Values {
	q := url.Values{}
	for k, v := range m {
		q[k] = []string{v}
	}
	return q
}
