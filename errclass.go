package gollmiver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
)

// ErrorClass says what kind of failure an *Error is.
type ErrorClass string

const (
	ClassAuth       ErrorClass = "auth"       // credential refused (401, 403)
	ClassRateLimit  ErrorClass = "rate_limit" // too many requests; wait and retry
	ClassQuota      ErrorClass = "quota"      // out of credit; retrying won't help
	ClassOverloaded ErrorClass = "overloaded" // provider busy (529, 503, "overloaded")
	ClassServer     ErrorClass = "server"     // other 5xx
	ClassNetwork    ErrorClass = "network"    // no response arrived
	ClassTimeout    ErrorClass = "timeout"    // deadline passed or 408
	ClassCanceled   ErrorClass = "canceled"   // the caller canceled
	ClassInvalid    ErrorClass = "invalid"    // the request was rejected (other 4xx, or refused before sending)
	ClassUnknown    ErrorClass = "unknown"
)

// Retryable reports whether trying again later may succeed.
func (c ErrorClass) Retryable() bool {
	switch c {
	case ClassRateLimit, ClassOverloaded, ClassServer, ClassNetwork, ClassTimeout:
		return true
	}
	return false
}

// Class classifies the failure from its status, the provider's error code
// and message, and the underlying error.
func (e *Error) Class() ErrorClass {
	switch {
	case errors.Is(e.Err, context.Canceled):
		return ClassCanceled
	case errors.Is(e.Err, context.DeadlineExceeded), errors.Is(e.Err, ErrStreamIdle):
		return ClassTimeout
	case errors.Is(e.Err, ErrMissingParam), errors.Is(e.Err, ErrUnsupported):
		return ClassInvalid
	}
	text := strings.ToLower(e.Code + " " + e.Message)
	switch {
	case strings.Contains(text, "insufficient_quota"), strings.Contains(text, "exceeded_current_quota"),
		strings.Contains(text, "billing"), strings.Contains(text, "credit balance"):
		return ClassQuota
	case strings.Contains(text, "overloaded"):
		return ClassOverloaded
	case strings.Contains(text, "rate_limit"):
		return ClassRateLimit
	case strings.Contains(text, "authentication_error"), strings.Contains(text, "permission_error"):
		return ClassAuth
	}
	switch s := e.StatusCode; {
	case s == http.StatusUnauthorized, s == http.StatusForbidden:
		return ClassAuth
	case s == http.StatusTooManyRequests:
		return ClassRateLimit
	case s == 529, s == http.StatusServiceUnavailable:
		return ClassOverloaded
	case s == http.StatusRequestTimeout, s == http.StatusGatewayTimeout:
		return ClassTimeout
	case s >= 500:
		return ClassServer
	case s >= 400:
		return ClassInvalid
	case s == 0:
		var ne net.Error
		if errors.As(e.Err, &ne) {
			if ne.Timeout() {
				return ClassTimeout
			}
			return ClassNetwork
		}
	}
	return ClassUnknown
}
