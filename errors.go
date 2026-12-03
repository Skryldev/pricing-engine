package pricing

import (
	"errors"
	"fmt"
	"strings"
)

// ErrorKind classifies domain errors by their nature. It lets callers branch
// on error categories without matching on individual codes.
type ErrorKind string

const (
	// KindValidation marks invalid input data or violated invariants.
	KindValidation ErrorKind = "validation"
	// KindConflict marks overlapping domain rules that cannot be resolved.
	KindConflict ErrorKind = "conflict"
	// KindPolicy marks violations of an explicit platform policy.
	KindPolicy ErrorKind = "policy_violation"
	// KindArithmetic marks overflow-safe arithmetic failures (overflow,
	// currency mismatches, invalid monetary operations).
	KindArithmetic ErrorKind = "arithmetic"
	// KindAmbiguous marks inputs that cannot be resolved deterministically.
	KindAmbiguous ErrorKind = "ambiguous_resolution"
)

// Valid reports whether k is one of the defined error kinds.
func (k ErrorKind) Valid() bool {
	switch k {
	case KindValidation, KindConflict, KindPolicy, KindArithmetic, KindAmbiguous:
		return true
	default:
		return false
	}
}

// String returns the string form of the kind.
func (k ErrorKind) String() string { return string(k) }

// Error is the typed domain error used across the whole engine. Every error
// carries a stable machine-readable Code and a Kind so callers can classify
// failures with errors.Is / errors.As.
//
// Sentinel prototypes: packages define package-level prototype errors (for
// example money.ErrCurrencyMismatch). Error.Is matches by Kind+Code, so any
// instance built with the same kind and code satisfies errors.Is against the
// prototype. This makes rich, contextual errors comparable to their sentinel.
type Error struct {
	Kind    ErrorKind `json:"kind"`
	Code    string    `json:"code"`
	Message string    `json:"message"`
	Cause   error     `json:"-"`
}

// Error implements the error interface with a deterministic format:
// "pricing: [<kind>/<code>] <message>[: <cause>]".
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "pricing: [%s/%s] %s", e.Kind, e.Code, e.Message)
	if e.Cause != nil {
		fmt.Fprintf(&b, ": %v", e.Cause)
	}
	return b.String()
}

// Unwrap exposes the wrapped cause for errors.Is / errors.As chains.
func (e *Error) Unwrap() error { return e.Cause }

// Is matches by Kind and Code, enabling sentinel-prototype comparison:
//
//	if errors.Is(err, money.ErrCurrencyMismatch) { ... }
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return e.Kind == t.Kind && e.Code == t.Code && t.Code != ""
}

// NewError builds a typed domain error. Kind must be a defined ErrorKind and
// code must not be empty.
func NewError(kind ErrorKind, code, message string) *Error {
	if !kind.Valid() {
		panic(fmt.Sprintf("pricing: unknown error kind %q", string(kind)))
	}
	if code == "" {
		panic("pricing: error code must not be empty")
	}
	return &Error{Kind: kind, Code: code, Message: message}
}

// NewErrorf is fmt.Sprintf-style NewError.
func NewErrorf(kind ErrorKind, code, format string, args ...any) *Error {
	return NewError(kind, code, fmt.Sprintf(format, args...))
}

// NewValidationError builds a KindValidation error.
func NewValidationError(code, format string, args ...any) *Error {
	return NewErrorf(KindValidation, code, format, args...)
}

// NewConflictError builds a KindConflict error.
func NewConflictError(code, format string, args ...any) *Error {
	return NewErrorf(KindConflict, code, format, args...)
}

// NewPolicyError builds a KindPolicy error.
func NewPolicyError(code, format string, args ...any) *Error {
	return NewErrorf(KindPolicy, code, format, args...)
}

// NewArithmeticError builds a KindArithmetic error.
func NewArithmeticError(code, format string, args ...any) *Error {
	return NewErrorf(KindArithmetic, code, format, args...)
}

// NewAmbiguousError builds a KindAmbiguous error.
func NewAmbiguousError(code, format string, args ...any) *Error {
	return NewErrorf(KindAmbiguous, code, format, args...)
}

// NewValidation builds a KindValidation error (alias of NewValidationError).
func NewValidation(code, format string, args ...any) *Error {
	return NewErrorf(KindValidation, code, format, args...)
}

// NewArithmetic builds a KindArithmetic error (alias of NewArithmeticError).
func NewArithmetic(code, format string, args ...any) *Error {
	return NewErrorf(KindArithmetic, code, format, args...)
}

// NewValidationErrorf builds a KindValidation error with formatted message.
func NewValidationErrorf(code, format string, args ...any) *Error {
	return NewErrorf(KindValidation, code, format, args...)
}

// NewConflictErrorf builds a KindConflict error with formatted message.
func NewConflictErrorf(code, format string, args ...any) *Error {
	return NewErrorf(KindConflict, code, format, args...)
}

// NewPolicyErrorf builds a KindPolicy error with formatted message.
func NewPolicyErrorf(code, format string, args ...any) *Error {
	return NewErrorf(KindPolicy, code, format, args...)
}

// NewArithmeticErrorf builds a KindArithmetic error with formatted message.
func NewArithmeticErrorf(code, format string, args ...any) *Error {
	return NewErrorf(KindArithmetic, code, format, args...)
}

// NewAmbiguousErrorf builds a KindAmbiguous error with formatted message.
func NewAmbiguousErrorf(code, format string, args ...any) *Error {
	return NewErrorf(KindAmbiguous, code, format, args...)
}

// IsKind reports whether err (or any error in its chain) is a *Error of the
// given kind.
func IsKind(err error, kind ErrorKind) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind == kind
	}
	return false
}

// HasCode reports whether err (or any error in its chain) is a *Error with
// the given code.
func HasCode(err error, code string) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Code == code
	}
	return false
}

// ErrorCode returns the stable code of the first *Error in the chain and
// whether one was found.
func ErrorCode(err error) (string, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e.Code, true
	}
	return "", false
}
