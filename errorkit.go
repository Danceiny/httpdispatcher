package httpdispatcher

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrorKind is a class of failure the dispatcher raises itself: what the host's
// error model has to be able to say for the dispatcher to refuse a request.
type ErrorKind int

const (
	// KindAuthentication: the caller is not who it claims to be, or presented
	// nothing valid.
	KindAuthentication ErrorKind = iota + 1
	// KindPermissionDenied: the caller is known and may not do this.
	KindPermissionDenied
	// KindNotFound: there is nothing at the path, or the object asked for.
	KindNotFound
	// KindParam: the request is malformed.
	KindParam
	// KindRateLimit: the caller is over its quota.
	KindRateLimit
	// KindDependency: something the dispatcher depends on failed, so no answer
	// about the request itself can be given (the session store is down, say).
	KindDependency
)

// Failure is what the dispatcher needs to read from an error to answer the
// client and to report it.
type Failure struct {
	// Kind is the kind the error was raised with, 0 when it is none of the
	// dispatcher's.
	Kind ErrorKind
	// Code is the business code the response envelope carries.
	Code int64
	// HTTPStatus is the response status; 0 leaves it at 200.
	HTTPStatus int
	// Name names the failure in error reports.
	Name string
	// Message is what the client is told, in the language the request asked for.
	Message func(lang string) string
	// Err is the error as the host made it, found inside whatever wraps it. It is
	// what the dispatcher passes on when it passes the failure on unchanged.
	Err error
}

// ErrorKit is how the dispatcher raises and reads failures. The error model is
// the host's: its codes, its messages, its languages and what it hides from the
// client. The kit is installed through Hooks.Errors.
type ErrorKit interface {
	// Raise makes the error for a failure of kind with msg as its message; "" keeps
	// the kind's own message, and then the kit may return the kind's one shared
	// error value.
	Raise(kind ErrorKind, msg string) error
	// Wrap makes cause the cause of a failure of kind.
	Wrap(kind ErrorKind, cause error) error
	// RaiseStatus is Raise with an explicit HTTP status, for a failure of kind
	// that the dispatcher answers with a more specific status (413 for a body
	// that is too large).
	RaiseStatus(kind ErrorKind, msg string, status int) error
	// RaiseUnclassified makes a failure that carries no business code, only an
	// HTTP status.
	RaiseUnclassified(msg string, status int) error
	// Ensure returns err if the kit understands it, and otherwise a failure the kit
	// does understand, whose cause is err. Ensure(nil) is nil.
	Ensure(err error) error
	// Describe reads err, which may be wrapped; ok is false for an error the kit
	// did not make.
	Describe(err error) (Failure, bool)
}

// errorKit is the installed kit, or the dispatcher's own.
func errorKit() ErrorKit {
	if hk.Errors != nil {
		return hk.Errors
	}
	return builtinErrors{}
}

func raise(kind ErrorKind, msg string) error { return errorKit().Raise(kind, msg) }

func raisef(kind ErrorKind, format string, args ...any) error {
	return errorKit().Raise(kind, fmt.Sprintf(format, args...))
}

func wrapAs(kind ErrorKind, cause error) error { return errorKit().Wrap(kind, cause) }

func raiseStatus(kind ErrorKind, msg string, status int) error {
	return errorKit().RaiseStatus(kind, msg, status)
}

func raiseUnclassified(msg string, status int) error {
	return errorKit().RaiseUnclassified(msg, status)
}

func ensureFailure(err error) error { return errorKit().Ensure(err) }

func describe(err error) (Failure, bool) { return errorKit().Describe(err) }

// ---- the dispatcher's own kit ---------------------------------------------------

// builtinErrors is the ErrorKit a host gets when it installs none: the business
// code of a kind is its HTTP status, the messages are English and fixed, and an
// error the dispatcher did not raise is not understood (so it is answered as an
// internal error). A dependency failure is a 503.
type builtinErrors struct{}

var builtinKinds = map[ErrorKind]struct {
	name   string
	status int
	msg    string
}{
	KindAuthentication:   {"AuthenticationErr", http.StatusUnauthorized, "authentication denied"},
	KindPermissionDenied: {"PermissionDeniedErr", http.StatusForbidden, "permission denied"},
	KindNotFound:         {"NotFoundErr", http.StatusNotFound, "not found"},
	KindParam:            {"ParamErr", http.StatusBadRequest, "param error"},
	KindRateLimit:        {"RateLimitErr", http.StatusTooManyRequests, "quota limit exceeded"},
	KindDependency:       {"DependencyErr", http.StatusServiceUnavailable, "dependency error"},
}

// builtinError is an error raised by builtinErrors.
type builtinError struct {
	kind   ErrorKind
	name   string
	code   int64
	status int
	msg    string
	cause  error
}

func (e *builtinError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.msg, e.cause)
	}
	return e.msg
}

func (e *builtinError) Unwrap() error { return e.cause }

func newBuiltin(kind ErrorKind, msg string, status int, cause error) error {
	info, ok := builtinKinds[kind]
	if !ok {
		return &builtinError{name: "", code: int64(status), status: status, msg: msg, cause: cause}
	}
	if msg == "" {
		msg = info.msg
	}
	if status == 0 {
		status = info.status
	}
	return &builtinError{kind: kind, name: info.name, code: int64(info.status), status: status, msg: msg, cause: cause}
}

func (builtinErrors) Raise(kind ErrorKind, msg string) error { return newBuiltin(kind, msg, 0, nil) }

func (builtinErrors) Wrap(kind ErrorKind, cause error) error { return newBuiltin(kind, "", 0, cause) }

func (builtinErrors) RaiseStatus(kind ErrorKind, msg string, status int) error {
	return newBuiltin(kind, msg, status, nil)
}

func (builtinErrors) RaiseUnclassified(msg string, status int) error {
	return &builtinError{msg: msg, status: status}
}

func (b builtinErrors) Ensure(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := b.Describe(err); ok {
		return err
	}
	return &builtinError{name: "SystemErr", code: http.StatusInternalServerError, status: http.StatusInternalServerError, msg: "system error", cause: err}
}

func (builtinErrors) Describe(err error) (Failure, bool) {
	var be *builtinError
	if !errors.As(err, &be) {
		return Failure{}, false
	}
	return Failure{
		Kind:       be.kind,
		Code:       be.code,
		HTTPStatus: be.status,
		Name:       be.name,
		Message:    func(string) string { return be.msg },
		Err:        be,
	}, true
}
