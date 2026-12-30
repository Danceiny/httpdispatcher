package apimeta

import (
	"context"
	"encoding"
	"encoding/json"
	"mime/multipart"
	"reflect"
)

// ctxParamType mirrors the context.Context detection the dispatcher's argument
// codecs do: context parameters are injected from the request, never decoded
// from the body.
var ctxParamType = reflect.TypeOf((*context.Context)(nil)).Elem()

var jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

// Structural mirrors of the dispatcher's multipart seam (strategy_param_multipart.go):
// a parameter implementing both is bound by DecodeMultipartRequest, not the
// JSON stream. Declared inline so apimeta need not import httpdispatcher.
type requestBodyLimiter interface{ MaxRequestBodyBytes() int64 }

type multipartRequestDecoder interface {
	DecodeMultipartRequest(*multipart.Reader) error
}

// IsRequestBindableInput reports whether the dispatcher can construct a value
// of type t from an HTTP request — JSON body, query string, or multipart form.
// Wiring methods take live dependencies — managers, caches, callbacks,
// interfaces, opaque runtime objects — that no request produces, yet any
// exported unannotated method used to become an HTTP route anyway (#32763).
// Such methods are internal wiring: the dispatcher refuses to register them,
// and `// @apidoc: -` (see ShouldSkipHTTPRegistration) is the explicit
// exemption.
func IsRequestBindableInput(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer,
		reflect.Complex64, reflect.Complex128:
		return false
	case reflect.Struct:
		ptr := reflect.PointerTo(t)
		// A custom UnmarshalJSON is an explicit JSON contract, even when every
		// field is json:"-" (BookingCopilotIngressTurn seals its ingress union
		// that way); a multipart decoder opts the type into form-data binding
		// (UploadBrandAssetReq). Otherwise an empty struct is a valid
		// empty-object contract, and an opaque runtime object (cron.Manager,
		// CacheInvalidationManager) — unexported or callback fields only — is
		// not constructible.
		if ptr.Implements(jsonUnmarshalerType) ||
			ptr.Implements(reflect.TypeOf((*requestBodyLimiter)(nil)).Elem()) &&
				ptr.Implements(reflect.TypeOf((*multipartRequestDecoder)(nil)).Elem()) {
			return true
		}
		return t.NumField() == 0 || hasRequestExportedField(t)
	case reflect.Map:
		// A JSON object; the values may be anything, including interface{}
		// (SendBulkMarketplaceNotifications variables).
		return t.Key().Kind() == reflect.String ||
			reflect.PointerTo(t.Key()).Implements(textUnmarshalerType)
	}
	return true
}

var textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()

func hasRequestExportedField(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		// Embedded exported types are DTO composition (the request-header
		// carriers: BaseHeader, dms RequestHeader) — a request reaches them.
		if f.Anonymous {
			return true
		}
		if f.Tag.Get("json") == "-" {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Func, reflect.Chan:
			// No request value populates a callback field; a struct whose only
			// exported fields are callbacks is a bundle of live dependencies
			// (e.g. RetailOnboardingChecks), not a request.
			continue
		}
		return true
	}
	return false
}

// FirstUnbindableParam walks a reflect.Method (receiver at In(0)) the way the
// dispatcher builds call arguments: context.Context parameters are injected,
// every other parameter is decoded from the request. It returns the first
// parameter type no request can construct, or nil when the method is
// registrable.
func FirstUnbindableParam(method reflect.Method) reflect.Type {
	for i := 1; i < method.Type.NumIn(); i++ {
		pt := method.Type.In(i)
		if pt == ctxParamType {
			continue
		}
		if !IsRequestBindableInput(pt) {
			return pt
		}
	}
	return nil
}
