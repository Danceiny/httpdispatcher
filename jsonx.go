package httpdispatcher

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/spf13/cast"
)

// The helpers in this file reproduce, behaviour for behaviour, the few functions
// the dispatcher used from hotel/common/utils so the engine does not import it.
// They are copies on purpose, not a redesign: the bytes they produce are stored
// in Redis (token records, cached responses) and read by other pods, so
// jsonx_contract_test.go compares every one of them with the original.

// jsonSizeWarningBytes marks the point where serialising a value stops being
// diagnostic and starts being log volume.
const jsonSizeWarningBytes = 10240

// jsonString is utils.ToJSON: a string passes through, nil becomes "" (not
// "null"), anything else is encoded with sonic's default configuration. A value
// that cannot be encoded yields "" and an error line; an encoding of 10 KiB or
// more yields a warning that names the function that asked for it.
func jsonString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	s, err := sonic.MarshalString(v)
	if err != nil {
		// The value itself is not logged: jsonString also encodes the response
		// cache item and the per-request envelope, so a failed encoding would
		// put the response body into an ERROR line, which common/log ships to
		// Sentry and GitHub (hotel-be#34987). The type and the caller say which
		// value failed and who asked for it.
		lg.Errorc(context.Background(), "ToJSON failed(%v) from value of type %T (caller=%s)", err, v, callerForJSON())
		return ""
	}
	if len(s) >= jsonSizeWarningBytes {
		lg.Warnc(context.Background(), "ToJSON too big %d (caller=%s)", len(s), callerForJSON())
	}
	return s
}

// jsonBytesE is utils.ToJSONBytesE.
func jsonBytesE(v interface{}) ([]byte, error) {
	return sonic.Marshal(v)
}

// silentJSON is utils.LogMarsh: sorted keys, and an encoding failure is swallowed.
func silentJSON(v interface{}) string {
	s, err := sonic.ConfigStd.MarshalToString(v)
	if err != nil {
		return ""
	}
	return s
}

// fromJSONString is utils.FromJSONE: "" decodes to the zero value.
func fromJSONString[T any](v string) (T, error) {
	var t T
	if v == "" {
		return t, nil
	}
	if err := sonic.UnmarshalString(v, &t); err != nil {
		return t, fmt.Errorf("FromJSONE failed(%v) from caller(%s<-%s<-%s) json(%s)", err, callerFuncName(2), callerFuncName(3), callerFuncName(4), v)
	}
	return t, nil
}

// fromJSONBytes is utils.FromJSONBytesE: empty input decodes to the zero value.
func fromJSONBytes[T any](v []byte) (T, error) {
	var t T
	if len(v) == 0 {
		return t, nil
	}
	if err := sonic.Unmarshal(v, &t); err != nil {
		return t, fmt.Errorf("FromJSONBytesE failed(%v) from caller(%s<-%s<-%s) json(%s)", err, callerFuncName(2), callerFuncName(3), callerFuncName(4), string(v))
	}
	return t, nil
}

// callerFuncName is utils.GetCallerFuncNameBySkip.
func callerFuncName(skip int) string {
	pc, _, _, ok := runtime.Caller(skip)
	if !ok {
		return "unknown"
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return "unknown"
	}
	return fn.Name()
}

// callerForJSON names the frame that asked for the JSON.
// Call stack: runtime.Caller -> callerFuncName -> callerForJSON ->
// jsonString -> <offender>.
func callerForJSON() string {
	return callerFuncName(3)
}

var (
	trueLooseLiterals = map[string]struct{}{
		"true": {}, "1": {}, "yes": {}, "y": {}, "on": {}, "t": {}, "enable": {}, "enabled": {},
	}
	falseLooseLiterals = map[string]struct{}{
		"false": {}, "0": {}, "no": {}, "n": {}, "off": {}, "f": {}, "disable": {}, "disabled": {},
	}
)

// toBoolLoose is utils.ToBoolLooseE: strings are trimmed, lower-cased and matched
// against the loose literals, anything else goes through cast.
func toBoolLoose(v any) (bool, error) {
	if v == nil {
		return false, nil
	}
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		key := strings.ToLower(strings.TrimSpace(x))
		if _, ok := trueLooseLiterals[key]; ok {
			return true, nil
		}
		if _, ok := falseLooseLiterals[key]; ok {
			return false, nil
		}
		return cast.ToBoolE(x)
	}
	return cast.ToBoolE(v)
}

// dedupe is utils.Deduplicate: first occurrence wins, order is kept, and an empty
// input is returned as it is.
func dedupe[T comparable](s []T) []T {
	if len(s) == 0 {
		return s
	}
	seen := make(map[T]struct{})
	result := make([]T, 0, len(s))
	for _, v := range s {
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			result = append(result, v)
		}
	}
	return result
}
