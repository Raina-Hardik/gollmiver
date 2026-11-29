package gollmiver

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrMissingParam means the provider requires a field the caller left
	// unset.
	ErrMissingParam = errors.New("gollmiver: missing required parameter")

	// ErrUnsupported means the provider or model cannot do what the
	// request asks, e.g. an image sent to a model without vision.
	ErrUnsupported = errors.New("gollmiver: unsupported by provider")

	// ErrUnknownDriver means no driver is registered under the name.
	ErrUnknownDriver = errors.New("gollmiver: unknown driver")

	// ErrStreamConsumed means a Stream was ranged a second time.
	ErrStreamConsumed = errors.New("gollmiver: stream already consumed")

	// ErrIncompleteStream means a Stream ended without a final Response.
	ErrIncompleteStream = errors.New("gollmiver: stream ended without a response")
)

// Error is a failed call. Every error a Provider returns or yields is an
// *Error, so the Wire report is always available. The exceptions are
// ErrStreamConsumed and ErrIncompleteStream from Once and Collect, which
// arise after the call itself.
//
//	var e *gollmiver.Error
//	if errors.As(err, &e) { log(e.Wire) }
type Error struct {
	// Driver is the driver that failed.
	Driver string

	// StatusCode is the HTTP status, or 0 if no response arrived.
	StatusCode int

	// Code and Message are the provider's own error code and message.
	Code    string
	Message string

	// RetryAfter is how long the provider asked callers to wait.
	RetryAfter time.Duration

	// Body is the provider's raw response body, if one arrived. It is
	// kept for debugging, or for callers that want to repair a reply
	// gollmiver could not read.
	Body string

	Wire Wire

	// Partial is what a stream delivered before it failed, when known
	// (e.g. after ErrStreamIdle). Its reasoning has no signatures, so it
	// cannot be replayed to providers that check history.
	Partial *Response

	// Err is the underlying error, e.g. ErrMissingParam or a network error.
	Err error
}

func (e *Error) Error() string {
	msg := "gollmiver: " + e.Driver
	if e.StatusCode != 0 {
		msg += fmt.Sprintf(": HTTP %d", e.StatusCode)
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.Err != nil {
		msg += ": " + strings.TrimPrefix(e.Err.Error(), "gollmiver: ")
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }
