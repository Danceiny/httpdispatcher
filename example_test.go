package httpdispatcher_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	hd "github.com/Danceiny/httpdispatcher"
)

type greetingService struct{}
type HelloRequest struct{}
type HelloResponse struct {
	Message string `json:"message"`
}

func (greetingService) Name() string { return "greeting" }
func (greetingService) Hello(context.Context, *HelloRequest) (*HelloResponse, error) {
	return &HelloResponse{Message: "hello"}, nil
}

func ExampleServiceDispatcher_Dispatch() {
	d, err := hd.NewServiceDispatcherBuilder().Build()
	if err != nil {
		panic(err)
	}
	d.RegisterService(greetingService{})
	// Only this demonstration endpoint is public.
	d.GetApiPaths()["/api/greeting/hello"].AuthMethod = "none"
	if err := d.Validate(); err != nil {
		panic(err)
	}
	w := httptest.NewRecorder()
	d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/greeting/hello", nil))
	fmt.Println(w.Code, w.Body.String())
	// Output:
	// 200 {"code":0,"msg":"","data":{"message":"hello"}}
}
