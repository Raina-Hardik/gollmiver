package gollmiver

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrStreamIdle means a stream sent nothing for longer than its idle
// timeout. It classifies as ClassTimeout.
var ErrStreamIdle = errors.New("gollmiver: stream idle")

// StreamIdleTimeout ends a stream that sends no chunk for d, counting from
// the request until the first chunk and then between chunks. A slow but
// steady stream is never cut; only a gap longer than d is.
//
// The stream ends with an *Error wrapping ErrStreamIdle. It carries the
// driver's Wire report and, in Partial, what arrived before the stall.
// Under retry middleware, place this inside retry so a stall before the
// first chunk is retried:
//
//	p = gollmiver.Wrap(p, retry.New(policy), gollmiver.StreamIdleTimeout(time.Minute))
//
// Reasoning models can think for a long time before their first chunk,
// and some send nothing while they do; pick d accordingly. Complete is not
// affected.
func StreamIdleTimeout(d time.Duration) Middleware {
	return func(next Provider) Provider { return &idleProvider{Provider: next, d: d} }
}

type idleProvider struct {
	Provider
	d time.Duration
}

func (p *idleProvider) Stream(ctx context.Context, req Request) Stream {
	return Once(func(yield func(Chunk, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		var mu sync.Mutex
		stalled := false
		timer := time.AfterFunc(p.d, func() {
			mu.Lock()
			stalled = true
			mu.Unlock()
			cancel()
		})
		defer timer.Stop()

		var partial partialReply
		for c, err := range p.Provider.Stream(ctx, req) {
			mu.Lock()
			fired := stalled
			mu.Unlock()
			if err != nil && fired {
				yield(Chunk{}, p.idleError(err, partial.response()))
				return
			}
			if err == nil {
				// If the timer fired just as this chunk arrived, the request
				// is already canceled: the next read fails and is reported
				// as the stall, with this chunk in Partial.
				if timer.Stop() {
					timer.Reset(p.d)
				}
				partial.add(c)
			}
			if !yield(c, err) {
				return
			}
		}
	})
}

func (p *idleProvider) idleError(err error, partial *Response) *Error {
	out := &Error{Driver: p.Name()}
	var e *Error
	if errors.As(err, &e) {
		cp := *e
		out = &cp
	}
	out.Err = fmt.Errorf("%w: no chunk for %v", ErrStreamIdle, p.d)
	out.Partial = partial
	return out
}

// partialReply collects streamed chunks.
type partialReply struct {
	text, reasoning string
	calls           []ToolCall
}

func (r *partialReply) add(c Chunk) {
	r.text += c.Text
	r.reasoning += c.Reasoning
	if d := c.ToolCall; d != nil {
		for len(r.calls) <= d.Index {
			r.calls = append(r.calls, ToolCall{})
		}
		tc := &r.calls[d.Index]
		if tc.ID == "" {
			tc.ID = d.ID
		}
		if tc.Name == "" {
			tc.Name = d.Name
		}
		tc.Arguments += d.Arguments
	}
}

func (r *partialReply) response() *Response {
	msg := Message{Role: RoleAssistant}
	if r.reasoning != "" {
		msg.Parts = append(msg.Parts, ReasoningPart{Text: r.reasoning})
	}
	if r.text != "" {
		msg.Parts = append(msg.Parts, TextPart{Text: r.text})
	}
	for _, c := range r.calls {
		msg.Parts = append(msg.Parts, c)
	}
	return &Response{Message: msg, FinishReason: FinishOther, RawFinishReason: "idle_timeout"}
}
