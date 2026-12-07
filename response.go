package gollmiver

import "time"

// Response is a completed chat reply.
type Response struct {
	// Message is the assistant's reply. Append it to the next request's
	// Messages as is.
	Message Message

	FinishReason FinishReason

	// RawFinishReason is the provider's own value.
	RawFinishReason string

	Usage Usage

	// Model is the model the provider says answered.
	Model string

	Wire Wire
}

// Text returns the reply's text.
func (r *Response) Text() string { return r.Message.Text() }

// FinishReason is why the model stopped.
type FinishReason string

const (
	FinishStop          FinishReason = "stop"
	FinishLength        FinishReason = "length"
	FinishToolCalls     FinishReason = "tool_calls"
	FinishContentFilter FinishReason = "content_filter"
	FinishOther         FinishReason = "other"
)

// Usage is token usage. A count the provider does not report is zero.
type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	TotalTokens      int `json:"total_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int `json:"reasoning_tokens,omitempty"`
}

// Wire reports what was actually sent. It is set on every Response and on
// every *Error, so callers never have to guess what reached the provider.
type Wire struct {
	// Sent holds the request body's top-level fields as sent, except
	// messages and tools.
	Sent map[string]any `json:"sent,omitempty"`

	// Adjustments lists every change quirks made to the request.
	Adjustments []Adjustment `json:"adjustments,omitempty"`

	// Attempts lists every HTTP attempt, retries included.
	Attempts []Attempt `json:"attempts,omitempty"`
}

// SendEvent describes one HTTP attempt. Config.OnSend receives it just
// before the request is sent.
type SendEvent struct {
	// Attempt counts the HTTP attempts of one call, starting at 1. A quirk
	// recovery counts as an attempt. A retry middleware that calls
	// WithAttemptBase continues the count across its tries.
	Attempt int

	// Body is the exact request body. It is a copy: changing it does not
	// change what is sent.
	Body []byte

	// Wire is what is known so far: Sent, the quirk Adjustments and the
	// attempts already made inside this driver call.
	Wire Wire
}

// Adjustment is one change a quirk made to a request.
type Adjustment struct {
	Quirk  string `json:"quirk"`
	Param  string `json:"param"`
	From   any    `json:"from,omitempty"` // nil when the param was unset
	To     any    `json:"to,omitempty"`   // nil when the param was dropped
	Reason string `json:"reason"`
}

// Attempt is one HTTP attempt.
type Attempt struct {
	StatusCode int           `json:"status_code,omitempty"` // 0 if no response
	Err        string        `json:"error,omitempty"`
	Class      ErrorClass    `json:"class,omitempty"`       // set on failed attempts
	RetryAfter time.Duration `json:"retry_after,omitempty"` // as the provider asked
	Wait       time.Duration `json:"wait,omitempty"`        // waited before the next attempt

	// Interrupted means the wait before the next attempt was cut short
	// because the context ended.
	Interrupted bool `json:"interrupted,omitempty"`
}
