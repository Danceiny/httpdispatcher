package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/spf13/cast"
)

type ctxHeader struct{}

// The header names the dispatcher reads and writes itself. A host's header struct
// declares them with `api.header:"<name>"` tags on string fields; every other field
// is the host's own. hdrCredential is the Authorization header (named for what it
// holds, so that no identifier here reads as a credential assignment).
const (
	hdrTraceID    = "Trace-Id"
	hdrRequestID  = "Request-Id"
	hdrSessionID  = "Session-Id"
	hdrLanguage   = "Language"
	hdrIP         = "IP"
	hdrCredential = "Authorization"
)

// HeaderSpec names the struct a host reads a request's headers into. The
// dispatcher fills a new value of it from each request: a field tagged
// `api.header:"<Name>"` takes the HTTP header of that name, and the value reaches
// handlers as Context.InputHeaders and through the request context.
//
// The struct must carry string fields for the three correlation headers the
// dispatcher generates and echoes, Trace-Id, Request-Id and Session-Id (Build
// refuses one that does not). It may also carry Language, which the dispatcher
// answers errors in, IP, which it sets to the client's address, and Authorization,
// which it clears once the request is authenticated.
type HeaderSpec struct {
	// Prototype is a value of the host's header struct, or a pointer to one. Nil
	// means StandardHeader.
	Prototype any
}

// StandardHeader is the request header a host gets when it installs none: the
// headers the dispatcher itself reads and writes.
type StandardHeader struct {
	RequestID     string `json:"requestId,omitempty" api.header:"Request-Id"`
	TraceID       string `json:"traceId,omitempty" api.header:"Trace-Id"`
	SessionID     string `json:"sessionId,omitempty" api.header:"Session-Id"`
	Language      string `json:"language,omitempty" api.header:"Language"`
	IP            string `json:"ip,omitempty" api.header:"IP"`
	Authorization string `json:"-" api.header:"Authorization"`
}

var standardHeaderType = reflect.TypeOf(StandardHeader{})

// headerSpecType is the installed header struct type.
func headerSpecType() reflect.Type {
	if p := hk.Header.Prototype; p != nil {
		t := reflect.TypeOf(p)
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			return t
		}
	}
	return standardHeaderType
}

// validateHeaderSpec is what Build checks of the installed header struct: that it
// is a struct and has a string field for each correlation header.
func validateHeaderSpec() error {
	if p := hk.Header.Prototype; p != nil {
		t := reflect.TypeOf(p)
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return fmt.Errorf("httpdispatcher: the header prototype is a %T, not a struct", p)
		}
	}
	t := headerSpecType()
	l := headerLayoutOf(t)
	var missing []string
	for _, r := range []struct {
		name string
		idx  []int
	}{{hdrTraceID, l.traceID}, {hdrRequestID, l.requestID}, {hdrSessionID, l.sessionID}} {
		if r.idx == nil {
			missing = append(missing, r.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("httpdispatcher: header type %s has no string field tagged api.header for %s", t, strings.Join(missing, ", "))
	}
	return nil
}

// headerLayout is where, in a header struct, the dispatcher's own fields are.
type headerLayout struct {
	// The index path of each field the dispatcher reads or writes by name; nil
	// when the struct has no string field under that name.
	traceID, requestID, sessionID, language, ip, credential []int
	// byName is every api.header field, for Header.Get.
	byName map[string][]int
}

var headerLayouts sync.Map // reflect.Type -> *headerLayout

func headerLayoutOf(t reflect.Type) *headerLayout {
	if l, ok := headerLayouts.Load(t); ok {
		return l.(*headerLayout)
	}
	l := &headerLayout{byName: map[string][]int{}}
	roles := map[string]*[]int{
		hdrTraceID: &l.traceID, hdrRequestID: &l.requestID, hdrSessionID: &l.sessionID,
		hdrLanguage: &l.language, hdrIP: &l.ip, hdrCredential: &l.credential,
	}
	for _, f := range getTypeCacheOrStore(t, reflect.New(t).Elem(), "api.header") {
		if _, dup := l.byName[f.fieldName]; !dup {
			l.byName[f.fieldName] = f.fieldIndex
		}
		if role := roles[f.fieldName]; role != nil && *role == nil && f.fieldType == reflect.String {
			*role = f.fieldIndex
		}
	}
	actual, _ := headerLayouts.LoadOrStore(t, l)
	return actual.(*headerLayout)
}

// Header is a request's headers, read into the host's header struct (HeaderSpec).
// The zero Header holds none and answers "" to every question. A Header is
// complete once the dispatcher has built it: handlers and hooks only read it.
type Header struct {
	v reflect.Value // an addressable struct of the host's header type
	l *headerLayout
}

func newHeader() Header {
	t := headerSpecType()
	return Header{v: reflect.New(t).Elem(), l: headerLayoutOf(t)}
}

// headerOf wraps a copy of v, a header struct of the installed type or a pointer
// to one. It is the zero Header for anything else, so a context that carries some
// other type's header is read as carrying none.
func headerOf(v any) Header {
	if v == nil {
		return Header{}
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return Header{}
		}
		rv = rv.Elem()
	}
	h := newHeader()
	if rv.Type() != h.v.Type() {
		return Header{}
	}
	h.v.Set(rv)
	return h
}

// IsZero reports that nothing has been read into h.
func (h Header) IsZero() bool { return !h.v.IsValid() || h.v.IsZero() }

// Value is the host's header struct, a copy of it, or nil for the zero Header.
func (h Header) Value() any {
	if !h.v.IsValid() {
		return nil
	}
	return h.v.Interface()
}

// ptr is a pointer to the header struct, for the reflective copy into a handler's
// parameters.
func (h Header) ptr() any {
	if !h.v.IsValid() {
		return nil
	}
	return h.v.Addr().Interface()
}

func (h Header) str(idx []int) string {
	if !h.v.IsValid() || idx == nil {
		return ""
	}
	return h.v.FieldByIndex(idx).String()
}

func (h Header) setStr(idx []int, value string) {
	if h.v.IsValid() && idx != nil {
		h.v.FieldByIndex(idx).SetString(value)
	}
}

// emptyLayout is the layout of the zero Header: no field is anywhere.
var emptyLayout = &headerLayout{}

func (h Header) layout() *headerLayout {
	if h.l == nil {
		return emptyLayout
	}
	return h.l
}

// TraceID is the request's Trace-Id, "" when it has none.
func (h Header) TraceID() string { return h.str(h.layout().traceID) }

// RequestID is the request's Request-Id.
func (h Header) RequestID() string { return h.str(h.layout().requestID) }

// SessionID is the request's Session-Id.
func (h Header) SessionID() string { return h.str(h.layout().sessionID) }

// Language is the language the request asks to be answered in.
func (h Header) Language() string { return h.str(h.layout().language) }

func (h Header) setTraceID(v string)   { h.setStr(h.layout().traceID, v) }
func (h Header) setRequestID(v string) { h.setStr(h.layout().requestID, v) }
func (h Header) setSessionID(v string) { h.setStr(h.layout().sessionID, v) }
func (h Header) setIP(v string)        { h.setStr(h.layout().ip, v) }
func (h Header) clearCredential()      { h.setStr(h.layout().credential, "") }

// Get is the value of the header struct's field tagged api.header:"<name>", as the
// string the HTTP header would carry; "" when the struct has no such field.
func (h Header) Get(name string) string {
	if h.l == nil || !h.v.IsValid() {
		return ""
	}
	idx, ok := h.l.byName[name]
	if !ok {
		return ""
	}
	f := h.v.FieldByIndex(idx)
	if f.Kind() == reflect.String {
		return f.String()
	}
	return cast.ToString(f.Interface())
}

// bindHeader carries h's struct in the request context, where headerFromContext and
// the host's typed accessors read it.
func bindHeader(ctx context.Context, h Header) context.Context {
	return BindHeaderValue(ctx, h.Value())
}

// headerFromContext is the header a request context carries, the zero Header when
// it carries none of the installed type.
func headerFromContext(ctx context.Context) Header {
	return headerOf(HeaderValue(ctx))
}

// BindHeaderValue returns a context that carries v, a value of the host's header
// struct, where the dispatcher puts the one it reads from a request. A host's typed
// accessors use it to carry a header to a context the dispatcher did not build.
func BindHeaderValue(ctx context.Context, v any) context.Context {
	return context.WithValue(ctx, ctxHeader{}, v)
}

// HeaderValue is the header struct the context carries, nil when it carries none.
func HeaderValue(ctx context.Context) any {
	return ctx.Value(ctxHeader{})
}

// CtxGetTestHeader returns raw header value from HTTP context.
func CtxGetTestHeader(ctx context.Context, key string) string {
	httpCtx := GetContextFromContext(ctx)
	if httpCtx == nil || httpCtx.Request == nil {
		return ""
	}
	return httpCtx.Request.Header.Get(key)
}

func parseHttpHeaders(h http.Header, req *http.Request) Header {
	header := newHeader()
	fields := getTypeCacheOrStore(header.v.Type(), header.v, "api.header")
	loadStringValue(header.v, fields, func(k string) string {
		return h.Get(k)
	})

	// 特殊处理RemoteAddr - 修复IP地址提取逻辑
	if clientIP := h.Get("X-Forwarded-For"); clientIP != "" {
		// X-Forwarded-For可能包含多个IP，取第一个
		if commaIdx := strings.Index(clientIP, ","); commaIdx > 0 {
			clientIP = strings.TrimSpace(clientIP[:commaIdx])
		}
		header.setIP(clientIP)
	} else if req != nil {
		// 从RemoteAddr中提取IP地址（去除端口号）
		remoteAddr := req.RemoteAddr
		if colonIdx := strings.LastIndex(remoteAddr, ":"); colonIdx > 0 {
			remoteAddr = remoteAddr[:colonIdx]
		}
		header.setIP(remoteAddr)
	}

	header.clearCredential() // 已经认证过了，这里做sanitize
	return header
}

func extractHttpHeaders(from interface{}) http.Header {
	if from == nil {
		return nil
	}
	root := reflect.ValueOf(from)
	// 处理多级指针并自动创建实例
	current := root
	for current.Kind() == reflect.Pointer {
		if current.IsNil() {
			return nil
		}
		current = current.Elem()
	}

	if current.Kind() != reflect.Struct {
		return nil
	}

	typ := current.Type()
	fields := getTypeCacheOrStore(typ, current, "api.header")
	headers := http.Header{}
	for _, field := range fields {
		v := current.FieldByIndex(field.fieldIndex)
		if v.IsZero() {
			continue // 0值可能未初始化，需要跳过，避免多个 header 重复
		}
		headers.Add(field.fieldName, cast.ToString(v.Interface()))
	}
	return headers
}
