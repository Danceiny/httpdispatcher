package httpdispatcher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"

	"github.com/bytedance/sonic"
)

// This file is the argument and response codec of the /internal/* route group:
// building a reflect.Call argument list from a method's own signature and a
// JSON request body, and encoding the result or the error. Registration, the
// source guard and the middleware chain stay in internal_dispatch.go.

// ctxType is used to detect context.Context params without importing context
// in the type-check (reflect.TypeOf comparison). errorType is already declared
// in service_dispatcher.go and reused here.
var ctxType = reflect.TypeOf((*context.Context)(nil)).Elem()

// parseArgsInternal builds the reflect.Call argument list for an arbitrary
// service method, driven by the method's own signature rather than the
// dispatcher's (ctx, *Req) convention. Rules:
//
//  1. The receiver is NOT part of args — MethodValue is already bound.
//  2. If the first non-receiver param is context.Context, inject r.Context().
//  3. Each remaining param is decoded from the request body (JSON object):
//     - if the param type is a struct/ptr-to-struct, decode the whole body into
//     it (the standard *Req shape).
//     - otherwise (primitive: string, int64, types.ID, …) decode the body into
//     a map[string]json.RawMessage and pick the value whose key matches the
//     param by name (from @param doc) or by JSON key uniqueness. For a
//     single-primitive-param method the body may also be a bare value.
//  4. A method with zero non-receiver params gets no args (ctx or otherwise).
//
// This is what lets GetCountryCodeByName(name string), GetAllCountries(), and
// GetRegion(ctx, id types.ID) all register and dispatch without an adapter.
func parseArgsInternal(ctx *Context, method reflect.Method) ([]reflect.Value, error) {
	mt := method.Type
	// reflect numbers params INCLUDING the receiver as In(0). Skip receiver.
	numParams := mt.NumIn() - 1 // excluding receiver

	// Fast path: no params at all (e.g. GetAllCountries). Return empty args.
	if numParams == 0 {
		return nil, nil
	}

	// Detect whether the first real param (In(1)) is context.Context.
	firstReal := mt.In(1)
	hasCtx := firstReal == ctxType

	// Read body once; reuse for all params.
	bodyBytes, err := readBody(ctx.Request)
	if err != nil {
		return nil, raiseUnclassified("internal: read body: "+err.Error(), http.StatusBadRequest)
	}

	var args []reflect.Value
	paramStart := 1 // In(1) is the first real param
	if hasCtx {
		args = append(args, reflect.ValueOf(ctx.Request.Context()))
		paramStart = 2
	}

	// If only ctx remains and no more params, we're done.
	if paramStart > mt.NumIn()-1 {
		return args, nil
	}

	// If there's exactly one remaining param and it's a struct/ptr-to-struct,
	// decode the whole body into it (the *Req fast path).
	if mt.NumIn()-paramStart == 1 {
		pt := mt.In(paramStart)
		if isStructOrPtr(pt) {
			val, derr := decodeInto(bodyBytes, pt)
			if derr != nil {
				return nil, raiseUnclassified("internal: decode body: "+sanitizeDecodeError(derr).Error(), http.StatusBadRequest)
			}
			args = append(args, val)
			return args, nil
		}
	}

	// Otherwise: primitive params. Parse body as a JSON object map and assign
	// each param by matching its expected type against a body key. Param names
	// come from MethodMeta.ParamNames (populated by @param doc comments) when
	// available; otherwise we fall back to matching by JSON key → type.
	bodyMap, _ := parseBodyMap(bodyBytes)
	meta := ctx.Metadata
	for i := paramStart; i <= mt.NumIn()-1; i++ {
		pt := mt.In(i)
		paramIdx := i - 1 // 0-based among non-receiver params
		name := ""
		if meta != nil && paramIdx < len(meta.ParamNames) {
			name = meta.ParamNames[paramIdx]
		}
		val, derr := decodePrimitiveParam(bodyBytes, bodyMap, pt, name, paramIdx)
		if derr != nil {
			return nil, raiseUnclassified("internal: decode param "+pt.String()+": "+sanitizeDecodeError(derr).Error(), http.StatusBadRequest)
		}
		args = append(args, val)
	}
	return args, nil
}

// parseRespInternal extracts the output value (and error) from arbitrary
// reflect.Call results. Unlike parseResp (which assumes exactly (value, error)
// or (error) shapes), this handles:
//   - 0 results → nil, nil
//   - 1 result: if it implements error → return the error; else return the value
//   - 2+ results: partition into error vs non-error. Return the single non-error
//     value if there's exactly one; if there are multiple non-error values,
//     marshal them as a JSON array (so a (string, bool) method serializes to
//     ["MT", true] and the client decodes with a small tuple struct).
//
// This never calls .Interface() on an error-typed value without first checking
// Implements(errorType), so a (string, bool) return can't panic the way
// parseResp's type assertion would.
func parseRespInternal(results []reflect.Value) (interface{}, error) {
	if len(results) == 0 {
		return nil, nil
	}
	var (
		err    error
		nonErr []interface{}
	)
	for _, r := range results {
		if r.Type().Implements(errorType) {
			if !r.IsNil() {
				err = r.Interface().(error)
			}
			continue
		}
		nonErr = append(nonErr, r.Interface())
	}
	if err != nil {
		return nil, err
	}
	switch len(nonErr) {
	case 0:
		return nil, nil
	case 1:
		return nonErr[0], nil
	default:
		// Multiple non-error returns (e.g. (string, bool)): surface as a JSON
		// array so the client can decode with a tuple struct. We return the
		// slice directly; responseMiddleware marshals it via sonic.
		return nonErr, nil
	}
}

// writeInternalError maps a dispatcher error to an HTTP response.
//
// The status comes from the host kit's Describe first — that is the read every
// other error path uses, and it is where a host error carries its HTTP status
// (hotel's bizerr exposes it as HTTPCode() int32, which the old StatusCode()
// int probe neither matched — int32 signature — nor would have read the right
// method: StatusCode() on a bizerr is the business code). The int-shaped
// StatusCode() probe stays as a fallback for kit failures that carry an HTTP
// status under that name. Both reads are guarded to real failure statuses
// [400, 600): hotel has business-signalling errors whose HTTP code is 200
// (ARIChangedErr, CreditLimitErr) — answering 200 would make the mssvc client
// decode the error envelope as a zero-value success and swallow the failure —
// and a business-code shape (100000xxx) must never become an HTTP status
// (hotel-be#35355).
func writeInternalError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if f, ok := describe(err); ok && f.HTTPStatus >= http.StatusBadRequest && f.HTTPStatus < 600 {
		status = f.HTTPStatus
	} else if he, ok := err.(interface{ StatusCode() int }); ok &&
		he.StatusCode() >= http.StatusBadRequest && he.StatusCode() < 600 {
		status = he.StatusCode()
	}
	body := err.Error()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	payload, perr := jsonBytesE(map[string]string{"error": body})
	if perr != nil {
		return
	}
	// 行尾换行是 Encoder 的既有输出；消费方（common/mssvc）会 TrimSpace，保留只为不额外改字节。
	_, _ = w.Write(append(payload, '\n'))
}

// --- helpers ---

func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	_ = r.Body.Close()
	return b, nil
}

func isStructOrPtr(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// decodeInto decodes bodyBytes into a new value of type t (struct or ptr-to-
// struct). Returns a reflect.Value ready for Call.
func decodeInto(bodyBytes []byte, t reflect.Type) (reflect.Value, error) {
	target := reflect.New(t.Elem()) // t is *Struct → **Struct? No: caller passes *Struct, elem is Struct
	if t.Kind() == reflect.Pointer {
		// *Struct → decode into New(Struct).Elem().Addr()
		target = reflect.New(t.Elem())
		if len(bodyBytes) > 0 {
			if err := sonic.Unmarshal(bodyBytes, target.Interface()); err != nil {
				return reflect.Value{}, err
			}
		}
		return target, nil // already *Struct
	}
	// Struct (value) — decode into New(Struct) then deref
	if len(bodyBytes) > 0 {
		if err := sonic.Unmarshal(bodyBytes, target.Interface()); err != nil {
			return reflect.Value{}, err
		}
	}
	return target.Elem(), nil
}

// parseBodyMap parses bodyBytes as a JSON object into map[string]json.RawMessage.
// Returns nil map for empty/non-object bodies (caller falls back).
func parseBodyMap(bodyBytes []byte) (map[string]json.RawMessage, error) {
	if len(bodyBytes) == 0 {
		return nil, nil
	}
	m := make(map[string]json.RawMessage)
	if err := sonic.Unmarshal(bodyBytes, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// decodePrimitiveParam decodes one primitive param from the body. Tries:
//  1. If name is known and present in bodyMap → decode that key into paramType.
//  2. If bodyMap has exactly one key → decode it into paramType.
//  3. If body is a bare value (not an object) → decode directly into paramType.
//  4. Else → zero value of paramType (graceful degradation).
func decodePrimitiveParam(bodyBytes []byte, bodyMap map[string]json.RawMessage, pt reflect.Type, name string, paramIdx int) (reflect.Value, error) {
	// Try by explicit name first.
	if name != "" && len(bodyMap) > 0 {
		if v, ok := bodyMap[name]; ok {
			return decodeRawInto(v, pt)
		}
	}
	// Try the sole key (single-param body like {"id":"42"}).
	if len(bodyMap) == 1 {
		for _, v := range bodyMap {
			return decodeRawInto(v, pt)
		}
	}
	// Try body as a bare scalar value (e.g. body is just `"42"` or `42`).
	if len(bodyBytes) > 0 && len(bodyMap) == 0 {
		return decodeRawInto(json.RawMessage(bodyBytes), pt)
	}
	// Fall back to zero value.
	return reflect.Zero(pt), nil
}

// decodeRawInto decodes a json.RawMessage into a new reflect.Value of type t.
func decodeRawInto(raw json.RawMessage, t reflect.Type) (reflect.Value, error) {
	target := reflect.New(t)
	if err := sonic.Unmarshal(raw, target.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return target.Elem(), nil
}
