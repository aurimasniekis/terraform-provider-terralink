package link

import (
	"errors"
	"fmt"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// Error is a structured error returned by handlers. Its Code is one of the
// protocol.Code* constants and determines the HTTP status and how the
// TerraLink provider reacts (for example not_found removes a resource from
// state during refresh).
//
// Handlers may return plain errors too: they are reported as "internal"
// without exposing the error text to the Terraform user.
type Error struct {
	Code    string
	Summary string
	Detail  string
	// Path is a JSON Pointer to the attribute concerned, for example "/name".
	Path string
	// RetryAfter hints when to retry rate_limited or unavailable errors.
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	msg := e.Code + ": " + e.Summary
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Path != "" {
		msg += " (at " + e.Path + ")"
	}
	return msg
}

// Errorf builds an Error with a formatted summary.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Summary: fmt.Sprintf(format, args...)}
}

// WithDetail returns a copy of the error with a detail message.
func (e *Error) WithDetail(format string, args ...any) *Error {
	c := *e
	c.Detail = fmt.Sprintf(format, args...)
	return &c
}

// AtPath returns a copy of the error attached to an attribute (a JSON
// Pointer such as "/container/image").
func (e *Error) AtPath(pointer string) *Error {
	c := *e
	c.Path = pointer
	return &c
}

// NotFound reports that the instance no longer exists.
func NotFound(format string, args ...any) *Error {
	return Errorf(protocol.CodeNotFound, format, args...)
}

// InvalidArgument reports a problem with a specific attribute.
func InvalidArgument(path, summary, detail string) *Error {
	return &Error{Code: protocol.CodeInvalidArgument, Summary: summary, Detail: detail, Path: path}
}

// Conflict reports a concurrent modification or uniqueness conflict.
func Conflict(format string, args ...any) *Error {
	return Errorf(protocol.CodeConflict, format, args...)
}

// PermissionDenied reports that the caller is authenticated but not allowed to
// perform the operation (HTTP 403). The provider does not retry it.
func PermissionDenied(format string, args ...any) *Error {
	return Errorf(protocol.CodePermissionDenied, format, args...)
}

// Unauthenticated reports that the request carries no valid credentials
// (HTTP 401). The provider does not retry it.
func Unauthenticated(format string, args ...any) *Error {
	return Errorf(protocol.CodeUnauthenticated, format, args...)
}

// Unavailable reports a transient failure that may be retried.
func Unavailable(retryAfter time.Duration, format string, args ...any) *Error {
	e := Errorf(protocol.CodeUnavailable, format, args...)
	e.RetryAfter = retryAfter
	return e
}

// RateLimited asks the caller to slow down; the provider retries after
// retryAfter (capped at 60s).
func RateLimited(retryAfter time.Duration, format string, args ...any) *Error {
	e := Errorf(protocol.CodeRateLimited, format, args...)
	e.RetryAfter = retryAfter
	return e
}

// ErrFrozen is returned when a Link is modified after Freeze.
var ErrFrozen = errors.New("terralink: link is frozen; registration after Freeze is not allowed")

// IsNotFound reports whether err is an Error with code not_found.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == protocol.CodeNotFound
}
