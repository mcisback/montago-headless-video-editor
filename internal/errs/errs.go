// Package errs defines the structured errors shared by every interface.
package errs

import (
	"context"
	"errors"
	"fmt"
)

type Code string

const (
	Internal    Code = "internal"
	Usage       Code = "usage"
	Validation  Code = "validation"
	NotFound    Code = "not_found"
	Conflict    Code = "conflict"
	Media       Code = "media"
	Render      Code = "render"
	Unsupported Code = "unsupported"
	Forbidden   Code = "forbidden"
	Canceled    Code = "canceled"
)

// Error is a failure with a stable code and, where useful, a next step.
type Error struct {
	Code    Code     `json:"code"`
	Message string   `json:"message"`
	Hint    string   `json:"hint,omitempty"`
	Details []string `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func New(code Code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

func (e *Error) WithHint(format string, a ...any) *Error {
	e.Hint = fmt.Sprintf(format, a...)
	return e
}

// From converts any error to an *Error.
func From(err error) *Error {
	var e *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &e):
		return e
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return New(Canceled, "operation canceled")
	}
	return New(Internal, "%s", err.Error())
}

// ExitCode maps an error to the documented process exit code.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	switch From(err).Code {
	case Usage:
		return 2
	case Validation:
		return 3
	case NotFound:
		return 4
	case Conflict:
		return 5
	case Media:
		return 6
	case Render:
		return 7
	case Unsupported:
		return 8
	case Forbidden:
		return 9
	case Canceled:
		return 130
	}
	return 1
}
