package httpdispatcher

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/bytedance/sonic/decoder"
)

// RequestBodyLimiter is an opt-in contract for endpoints whose typed request
// must be rejected before the dispatcher buffers or decodes an oversized body.
// A non-positive limit preserves the dispatcher default.
type RequestBodyLimiter interface {
	MaxRequestBodyBytes() int64
}

// countingReadCloser tracks how many body bytes were consumed so a decode
// EOF can be told apart from a genuinely empty request body.
type countingReadCloser struct {
	rc        io.ReadCloser
	readBytes int64
}

// sanitizeDecodeError collapses a JSON decode failure into a fixed shape that
// names the error kind and the byte offset but never the request body. sonic's
// decode errors carry the whole request source (Src) and their Error() text
// embeds a ~32-byte window of it around the failure position, so formatting
// them with %v puts body fragments — password fields included — into the 400
// response msg (hotel-be#35162; the UAT positive control leaked a probe
// password verbatim).
//
// sonic exposes those errors in two shapes, and which one a build gets is a
// build-tag decision inside sonic: the native decoder returns its own
// api.SyntaxError / api.MismatchTypeError with the offset in Pos, while the
// compat variant is encoding/json underneath and returns
// *json.SyntaxError / *json.UnmarshalTypeError with the offset in Offset. The
// two families are different types, so an errors.As against one does not match
// an error from the other, and the offset field is spelled differently in each.
// Naming a sonic field therefore fails to compile against the other variant —
// which broke the hotel's bridge generator — and matching only one variant
// leaves the other one reporting its own shape. So the shape is read without
// naming either: the kind comes from the error's type name and the offset from
// whichever exported field carries it.
//
// Errors that are not JSON decode failures (io.EOF, the truncated-body wrap)
// carry no body and pass through unchanged — the caller's EOF handling and its
// messages depend on them.
func sanitizeDecodeError(err error) error {
	if err == nil {
		return nil
	}
	kind, ok := decodeErrorKind(err)
	if !ok {
		return err
	}
	if offset, ok := decodeErrorOffset(err); ok {
		return fmt.Errorf("%s at offset %d", kind, offset)
	}
	return fmt.Errorf("%s", kind)
}

// decodeErrorKind names a JSON decode failure by the type it arrives as.
func decodeErrorKind(err error) (string, bool) {
	name := reflect.TypeOf(err).String()
	switch {
	case strings.Contains(name, "SyntaxError"):
		return "json syntax error", true
	case strings.Contains(name, "MismatchTypeError"), strings.Contains(name, "UnmarshalTypeError"):
		return "json type mismatch", true
	}
	return "", false
}

// decodeErrorOffset reads the byte offset out of a decode error. It is spelled
// Pos on sonic's own errors and Offset on encoding/json's, and only an
// exported field can be read, so both names are tried.
func decodeErrorOffset(err any) (int, bool) {
	value := reflect.ValueOf(err)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return 0, false
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, false
	}
	for _, name := range []string{"Pos", "Offset"} {
		field := value.FieldByName(name)
		// CanInterface is false for an unexported field, and an unexported
		// field cannot be read as a number without panicking.
		if field.IsValid() && field.CanInterface() && field.CanInt() {
			return int(field.Int()), true
		}
	}
	return 0, false
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	c.readBytes += int64(n)
	return n, err
}

func (c *countingReadCloser) Close() error {
	return c.rc.Close()
}

// parseArgs 解析函数参数
func (s *ServiceDispatcher) parseArgs(c *Context, method reflect.Value) (header Header, args []reflect.Value, err error) {
	header = c.ensureRequestContextAndRecorder()
	r := c.Request
	ctx := r.Context()
	rec := c.Recorder
	if c.Metadata != nil && c.Metadata.SuppressHBLog && rec != nil {
		// This runs before the raw body snapshot below. Endpoints with an
		// unsaved credential draft must never create an HBLog history entry.
		rec.Suppress()
	}

	multipartBody := methodAcceptsMultipart(method)
	if multipartBody && rec != nil {
		rec.SetInputBody("")
	}
	if !multipartBody && (r.Method == http.MethodPost || r.Method == http.MethodPut) && rec != nil && rec.InputBody() == "" {
		bodyBytes, readErr := snapshotRequestBody(r, requestBodyLimit(method))
		if readErr != nil {
			if f, ok := describe(readErr); ok {
				return header, nil, f.Err
			}
			return header, nil, raiseStatus(KindParam, fmt.Sprintf("failed to read request body: %v", readErr), http.StatusBadRequest)
		}
		rec.SetInputBody(string(bodyBytes))
	}

	args = append(args, reflect.ValueOf(ctx))

	// 处理函数参数解析
	if method.Type().NumIn() > 1 {
		// 检查第二个参数是否为结构体类型（包括指针）
		paramType := method.Type().In(1)
		// 处理指针类型，获取实际类型
		actualType := paramType
		if paramType.Kind() == reflect.Pointer {
			actualType = paramType.Elem()
		}

		if actualType.Kind() == reflect.Struct {
			// 原有的结构体参数解析逻辑
			inputPtr := reflect.New(actualType)
			input := inputPtr.Elem()

			if multipartInput, ok := inputPtr.Interface().(MultipartRequestDecoder); ok {
				if err := decodeMultipartRequest(c, multipartInput); err != nil {
					return header, nil, err
				}
			} else if r.Method == http.MethodPost || r.Method == http.MethodPut {
				body := &countingReadCloser{rc: r.Body}
				err = decoder.NewStreamDecoder(body).Decode(inputPtr.Interface())
				if errors.Is(err, io.EOF) {
					if body.readBytes == 0 { // Body为空
						err = ParseQueryURLString(r.URL.RawQuery, inputPtr.Interface())
					} else {
						// EOF after reading body bytes means truncated JSON.
						// Falling through to the query fallback would silently
						// hand the handler a zero-value struct.
						err = fmt.Errorf("truncated request body: %w", err)
					}
				}
			} else if r.Method == http.MethodGet {
				err = ParseQueryURLString(r.URL.RawQuery, inputPtr.Interface())
			}
			if err != nil {
				return header, nil, raiseStatus(KindParam, fmt.Sprintf("invalid request: %v", sanitizeDecodeError(err)), http.StatusBadRequest)
			}

			if input.IsValid() { // !input.IsZero?
				// 通用参数，防止被覆盖，延后解析
				if hp := header.ptr(); hp != nil {
					CopyFields(hp, inputPtr.Interface())
				}
				// 注入调用方（operator 字段）：填什么由宿主的 PrincipalOps 决定
				if operator := callerOperator(c); operator != nil {
					InjectFieldByTag(inputPtr.Interface(), "operator", operator)
				}

				if method.Type().NumIn() == 2 && input.Kind() == reflect.Pointer && input.IsNil() {
					return header, nil, raiseStatus(KindParam, "Empty Params", http.StatusBadRequest)
				}
				FillDefaultValues(inputPtr.Interface())
				if getter, ok := inputPtr.Interface().(BizRefGetter); ok && rec != nil {
					rec.SetBizRef(getter.GetBizType(), getter.GetBizId())
				}
				// 如果原参数是指针类型，返回指针
				if paramType.Kind() == reflect.Pointer {
					args = append(args, input.Addr())
				} else {
					args = append(args, input)
				}
			}
		} else {
			// 新的基础类型参数解析逻辑（支持注释参数名）
			// 从 MethodMeta 获取参数名列表
			paramNames := c.Metadata.ParamNames

			// 获取所有参数（跳过第一个context参数）
			for i := 1; i < method.Type().NumIn(); i++ {
				paramType := method.Type().In(i)
				// 获取该参数的名称（如果有）
				var paramName string
				paramIndex := i - 1 // 跳过context，所以索引-1
				if paramIndex < len(paramNames) {
					paramName = paramNames[paramIndex]
				}
				paramValue, err := s.parseSingleParam(r, paramType, i, paramName)
				if err != nil {
					return header, nil, err
				}
				args = append(args, paramValue)
			}
		}
	}

	return header, args, nil
}

func requestBodyLimit(method reflect.Value) int64 {
	if !method.IsValid() || method.Type().NumIn() < 2 {
		return 0
	}
	paramType := method.Type().In(1)
	var candidate reflect.Value
	if paramType.Kind() == reflect.Pointer {
		candidate = reflect.New(paramType.Elem())
	} else {
		candidate = reflect.New(paramType)
	}
	limiter, ok := candidate.Interface().(RequestBodyLimiter)
	if !ok {
		return 0
	}
	return limiter.MaxRequestBodyBytes()
}

func snapshotRequestBody(r *http.Request, maxBytes int64) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	if maxBytes > 0 && r.ContentLength > maxBytes {
		return nil, raiseStatus(
			KindParam,
			fmt.Sprintf("request body exceeds %d bytes", maxBytes),
			http.StatusRequestEntityTooLarge,
		)
	}

	reader := io.Reader(r.Body)
	if maxBytes > 0 {
		reader = io.LimitReader(r.Body, maxBytes+1)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(body)) > maxBytes {
		return nil, raiseStatus(
			KindParam,
			fmt.Sprintf("request body exceeds %d bytes", maxBytes),
			http.StatusRequestEntityTooLarge,
		)
	}

	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, nil
}

// parseSingleParam 解析单个函数参数（使用给定的参数名）
func (s *ServiceDispatcher) parseSingleParam(r *http.Request, paramType reflect.Type, paramIndex int, paramName string) (reflect.Value, error) {
	// 创建参数实例
	paramValue := reflect.New(paramType).Elem()

	// 生成参数名变体列表
	paramNames := s.getParamNameVariants(paramType, paramIndex, paramName)

	// 临时调试（已禁用）
	//log.Info(fmt.Sprintf("[DEBUG parseSingleParam] paramName=%s, paramNames=%v, query=%s", paramName, paramNames, r.URL.RawQuery))

	// 策略1: 尝试从query参数中解析
	for _, name := range paramNames {
		err := s.parseParamFromQueryByName(r, paramValue, name)
		if err == nil {
			//log.Info(fmt.Sprintf("[DEBUG parseSingleParam] Successfully parsed %s=%v", name, paramValue.Interface()))
			return paramValue, nil
		}
		// 如果错误不是"参数不存在"，说明参数存在但解析失败，应该返回错误
		if err != nil && !strings.Contains(err.Error(), "not found") {
			return paramValue, raisef(KindParam, "invalid parameter %s: %v", name, err)
		}
	}

	//log.Info(fmt.Sprintf("[DEBUG parseSingleParam] Failed to parse param, returning zero value for type %v", paramType.Kind()))

	// 策略2: 尝试从body中解析（如果是结构体类型）
	actualType := paramType
	if paramType.Kind() == reflect.Pointer {
		actualType = paramType.Elem()
	}
	if actualType.Kind() == reflect.Struct {
		if err := s.parseStructFromBody(r, paramValue); err == nil {
			return paramValue, nil
		}
	}

	// 策略3: 尝试从body中解析单个值
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := s.parseSingleValueFromBody(r, paramValue); err == nil {
			return paramValue, nil
		}
	}

	// 如果都失败了，返回零值
	return paramValue, nil
}
