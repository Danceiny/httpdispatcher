package httpdispatcher

import (
	"net/http"

	"github.com/spf13/cast"
)

// buildSentryTagsAndExtra 构建 Sentry 上报所需的 tags 和 extra 信息
func buildSentryTagsAndExtra(ctx *Context, err error, errorType string, httpStatus int, failure *Failure) (map[string]string, map[string]interface{}) {
	tags := map[string]string{
		"service":     ctx.RouteInfo.Service,
		"method":      ctx.RouteInfo.Method,
		"path":        ctx.Request.URL.Path,
		"error_type":  errorType,
		"http_status": cast.ToString(httpStatus),
	}

	if failure != nil {
		tags["bizerr_name"] = failure.Name
		tags["bizerr_code"] = cast.ToString(failure.Code)
	}

	extra := map[string]interface{}{
		"request_method": ctx.Request.Method,
		"request_url":    ctx.Request.URL.String(),
		"user_agent":     ctx.Request.UserAgent(),
		"remote_addr":    ctx.Request.RemoteAddr,
		"error_message":  err.Error(),
	}

	if ctx.Input != nil {
		extra["request_input"] = ctx.Input
	}

	addCallerFields(ctx, ReportError, extra)

	return tags, extra
}

// suppressesSensitiveTelemetry keeps transient secret-bearing drafts out of
// error reporting as well as HBLog. These endpoints deliberately trade
// diagnostic capture for ensuring that an unsaved credential never reaches a
// persistence-backed telemetry sink.
func suppressesSensitiveTelemetry(ctx *Context) bool {
	return ctx != nil && ctx.Metadata != nil && ctx.Metadata.SuppressHBLog
}

func (s *ServiceDispatcher) renderError(ctx *Context, err error) error {
	// Callers pass already-normalized errors; nil means classified as a client
	// abort upstream — nothing to render or report.
	if err == nil {
		return nil
	}
	err = normalizeUnhandledError(ctx.Request.Context(), err)
	if f, ok := describe(err); ok {
		caller := callerLabels(ctx)
		mt.APICallBizErrCount(ctx.Request.Context(),
			ctx.RouteInfo.Service, ctx.RouteInfo.Method,
			caller.Tenant, caller.Customer,
			caller.APIKey, cast.ToString(f.Code),
		)

		if f.HTTPStatus >= http.StatusInternalServerError && !suppressesSensitiveTelemetry(ctx) {
			tags, extra := buildSentryTagsAndExtra(ctx, err, "biz_error_internal_server_error", f.HTTPStatus, &f)
			hostFns.ReportException(ctx.Request.Context(), err, tags, extra)
		}

		return ctx.ErrJson(f.Err)
	}

	// 对于非业务错误（如系统错误、未知错误等），发送到 Sentry
	caller := callerLabels(ctx)
	mt.APICallBizErrCount(ctx.Request.Context(),
		ctx.RouteInfo.Service, ctx.RouteInfo.Method,
		caller.Tenant, caller.Customer,
		caller.APIKey, cast.ToString(http.StatusInternalServerError),
	)

	if !suppressesSensitiveTelemetry(ctx) {
		tags, extra := buildSentryTagsAndExtra(ctx, err, "internal_server_error", http.StatusInternalServerError, nil)
		hostFns.ReportException(ctx.Request.Context(), err, tags, extra)
	}

	return ctx.InternalUnknownError(err)
}

func (s *ServiceDispatcher) responseMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		err := next(ctx)
		if err != nil {
			return err
		}

		// 统一响应格式
		return ctx.OkJson()
	}
}
