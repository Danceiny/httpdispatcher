package httpdispatcher

import (
	"fmt"
	"reflect"
	"runtime/debug"
)

// recoveryMiddleware 恢复中间件，捕获 panic 并转换为 error
func (s *ServiceDispatcher) recoveryMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) (err error) {
		defer func() {
			if r := recover(); r != nil {
				// 记录堆栈信息（生产环境建议异步记录）
				stack := debug.Stack()

				// 捕获 panic 并转换为 error
				err = fmt.Errorf("internal server panic: %v", r)

				// 记录日志
				lg.Errorc(ctx.Request.Context(), "[PANIC] %s route(%v)\n%s", r, ctx.RouteInfo, string(stack))

				// 发送到 Sentry
				tags := map[string]string{
					"service": ctx.RouteInfo.Service,
					"method":  ctx.RouteInfo.Method,
					"path":    ctx.Request.URL.Path,
				}

				extra := map[string]interface{}{
					"request_method": ctx.Request.Method,
					"request_url":    ctx.Request.URL.String(),
					"user_agent":     ctx.Request.UserAgent(),
					"remote_addr":    ctx.Request.RemoteAddr,
					"stack_trace":    string(stack),
				}

				// 添加调用方信息（如果宿主知道）
				addCallerFields(ctx, ReportPanic, extra)

				hostFns.ReportPanic(ctx.Request.Context(), r, tags, extra)
			}
		}()

		// 执行后续中间件链
		return next(ctx)
	}
}

// parseResp 解析方法返回值
func (s *ServiceDispatcher) parseResp(results []reflect.Value) (out interface{}, err error) {
	switch len(results) {
	case 1:
		if errVal := results[0]; !errVal.IsNil() {
			return nil, errVal.Interface().(error)
		}
	case 2:
		out = results[0].Interface()
		if errVal := results[1]; !errVal.IsNil() {
			err = errVal.Interface().(error)
		}
		return out, err
	}
	return nil, nil
}
