package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/toolname"
)

// event is one SSE event of a streamed reply.
type event struct {
	Type         string    `json:"type"`
	Index        int       `json:"index"`
	Message      *message  `json:"message"`
	ContentBlock *block    `json:"content_block"`
	Delta        delta     `json:"delta"`
	Usage        *usage    `json:"usage"`
	Error        *apiError `json:"error"`
}

type delta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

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
			m       message
			blocks  []block
			toolIdx = map[int]int{} // block index -> tool call index
			stopped bool
		)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
			if !ok {
				continue
			}
			var ev event
			if err := json.Unmarshal(bytes.TrimSpace(data), &ev); err != nil {
				yield(gollmiver.Chunk{}, p.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode stream event: %w", err)))
				return
			}
			var chunk gollmiver.Chunk
			switch ev.Type {
			case "message_start":
				if ev.Message != nil {
					m.Model, m.Usage = ev.Message.Model, ev.Message.Usage
				}
			case "content_block_start":
				if ev.ContentBlock == nil {
					continue
				}
				if ev.Index >= len(blocks) {
					blocks = slices.Grow(blocks, ev.Index+1-len(blocks))[:ev.Index+1]
				}
				b := *ev.ContentBlock
				b.Input = nil // arrives as input_json_delta
				blocks[ev.Index] = b
				if b.Type == "tool_use" {
					toolIdx[ev.Index] = len(toolIdx)
					chunk.ToolCall = &gollmiver.ToolCallDelta{Index: toolIdx[ev.Index], ID: b.ID, Name: b.Name}
				}
			case "content_block_delta":
				if ev.Index >= len(blocks) {
					continue
				}
				b := &blocks[ev.Index]
				switch ev.Delta.Type {
				case "text_delta":
					b.Text += ev.Delta.Text
					chunk.Text = ev.Delta.Text
				case "thinking_delta":
					b.Thinking += ev.Delta.Thinking
					chunk.Reasoning = ev.Delta.Thinking
				case "signature_delta":
					b.Signature += ev.Delta.Signature
				case "input_json_delta":
					b.Input = append(b.Input, ev.Delta.PartialJSON...)
					chunk.ToolCall = &gollmiver.ToolCallDelta{Index: toolIdx[ev.Index], Arguments: ev.Delta.PartialJSON}
				}
			case "message_delta":
				m.StopReason = cmpOr(ev.Delta.StopReason, m.StopReason)
				if ev.Usage != nil {
					// Counts here are cumulative; keep earlier ones it omits.
					m.Usage.OutputTokens = ev.Usage.OutputTokens
					m.Usage.InputTokens = max(m.Usage.InputTokens, ev.Usage.InputTokens)
					m.Usage.CacheReadTokens = max(m.Usage.CacheReadTokens, ev.Usage.CacheReadTokens)
					m.Usage.CacheCreationTokens = max(m.Usage.CacheCreationTokens, ev.Usage.CacheCreationTokens)
				}
			case "message_stop":
				stopped = true
			case "error":
				e := p.kit.FailBody(wire, resp.StatusCode, data, errors.New("stream error"))
				if ev.Error != nil {
					e.Code, e.Message = ev.Error.Type, ev.Error.Message
				}
				yield(gollmiver.Chunk{}, e)
				return
			}
			if chunk != (gollmiver.Chunk{}) && !yield(chunk, nil) {
				return
			}
			if stopped {
				break
			}
		}
		if err := sc.Err(); err != nil {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, err))
			return
		}
		if !stopped {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, gollmiver.ErrIncompleteStream))
			return
		}
		for i := range blocks {
			if blocks[i].Type == "tool_use" && len(blocks[i].Input) == 0 {
				blocks[i].Input = json.RawMessage("{}")
			}
		}
		m.Content = blocks
		r := m.response()
		r.Wire = *wire
		yield(gollmiver.Chunk{Response: r}, nil)
	}))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
