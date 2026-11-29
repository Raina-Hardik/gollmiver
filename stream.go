package gollmiver

import (
	"iter"
	"sync/atomic"
)

// Stream yields a reply as it arrives.
//
// Rules every driver follows:
//   - A Stream can be ranged once. Ranging it again yields ErrStreamConsumed.
//     The request is sent when ranging starts.
//   - An error is yielded once, with a zero Chunk, and ends the stream. That
//     includes errors before anything is sent, like ErrUnsupported.
//   - The last chunk carries the complete Response, with Usage and Wire.
//   - Breaking out of the loop early closes the connection.
type Stream = iter.Seq2[Chunk, error]

// Chunk is one piece of a streamed reply.
type Chunk struct {
	// Text is new reply text.
	Text string

	// Reasoning is new readable reasoning text.
	Reasoning string

	// ToolCall is a fragment of a tool call.
	ToolCall *ToolCallDelta

	// Response is set on the last chunk only.
	Response *Response
}

// ToolCallDelta is a fragment of a streamed tool call. Fragments with the
// same Index belong to the same call.
type ToolCallDelta struct {
	Index     int
	ID        string // set on the first fragment
	Name      string // set on the first fragment
	Arguments string // the next piece of the raw JSON arguments
}

// Once makes s single-use: ranging it a second time yields
// ErrStreamConsumed. Drivers wrap their streams with it.
func Once(s Stream) Stream {
	var used atomic.Bool
	return func(yield func(Chunk, error) bool) {
		if used.Swap(true) {
			yield(Chunk{}, ErrStreamConsumed)
			return
		}
		s(yield)
	}
}

// Collect ranges s and returns its final Response.
func Collect(s Stream) (*Response, error) {
	for c, err := range s {
		if err != nil {
			return nil, err
		}
		if c.Response != nil {
			return c.Response, nil
		}
	}
	return nil, ErrIncompleteStream
}
