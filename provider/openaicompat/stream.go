package openaicompat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/toolname"
)

// Stream sends a request with stream=true and yields the reply as it
// arrives. See gollmiver.Stream for the rules it follows.
func (p *Provider) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	names := toolname.For(req)
	return names.Stream(gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		resp, wire, err := p.kit.Send(ctx, names.Wire(req), true)
		if err != nil {
			yield(gollmiver.Chunk{}, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		var (
			model, finish   string
			text, reasoning []byte
			calls           []gollmiver.ToolCall
			u               *usage
		)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
			if !ok {
				continue // comments, event names, blank lines
			}
			data = bytes.TrimSpace(data)
			if string(data) == "[DONE]" {
				break
			}
			var ev chatResponse
			if err := json.Unmarshal(data, &ev); err != nil {
				e := p.kit.Fail(wire, resp.StatusCode, fmt.Errorf("decode stream event: %w", err))
				e.Body = string(data)
				yield(gollmiver.Chunk{}, e)
				return
			}
			if ce := ev.choiceError(); ce != nil && ev.Error == nil {
				ev.Error = ce
			}
			if ev.Error != nil {
				e := p.kit.Fail(wire, resp.StatusCode, fmt.Errorf("stream error"))
				e.Message, e.Code, e.Body = ev.Error.Message, ev.Error.code(), string(data)
				yield(gollmiver.Chunk{}, e)
				return
			}
			model = cmpOr(ev.Model, model)
			if ev.Usage != nil {
				u = ev.Usage
			}
			for _, c := range ev.Choices {
				if c.Index != 0 {
					continue
				}
				finish = cmpOr(c.FinishReason, finish)
				var chunk gollmiver.Chunk
				if c.Delta.Content != nil {
					chunk.Text = *c.Delta.Content
					text = append(text, chunk.Text...)
				}
				chunk.Reasoning = cmpOr(c.Delta.ReasoningContent, c.Delta.Reasoning)
				reasoning = append(reasoning, chunk.Reasoning...)
				if chunk.Text != "" || chunk.Reasoning != "" {
					if !yield(chunk, nil) {
						return
					}
				}
				for _, tc := range c.Delta.ToolCalls {
					calls = mergeCall(calls, tc)
					d := &gollmiver.ToolCallDelta{Index: tc.Index, ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments}
					if !yield(gollmiver.Chunk{ToolCall: d}, nil) {
						return
					}
				}
			}
		}
		if err := sc.Err(); err != nil {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, err))
			return
		}
		if finish == "" {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, gollmiver.ErrIncompleteStream))
			return
		}
		r := p.response(model, string(text), string(reasoning), calls, finish, u)
		r.Wire = *wire
		yield(gollmiver.Chunk{Response: r}, nil)
	}))
}

// mergeCall folds a tool call fragment into calls, by index.
func mergeCall(calls []gollmiver.ToolCall, tc wireCall) []gollmiver.ToolCall {
	if tc.Index >= len(calls) {
		calls = slices.Grow(calls, tc.Index+1-len(calls))[:tc.Index+1]
	}
	c := &calls[tc.Index]
	// Some servers repeat the ID and name in every fragment; keep the first.
	c.ID = cmpOr(c.ID, tc.ID)
	c.Name = cmpOr(c.Name, tc.Function.Name)
	c.Arguments += tc.Function.Arguments
	return calls
}
