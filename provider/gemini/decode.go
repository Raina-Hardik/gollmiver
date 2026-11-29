package gemini

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/toolname"
)

type response struct {
	Candidates []struct {
		Content struct {
			Parts []part `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
		TotalTokenCount         int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
	ModelVersion string    `json:"modelVersion"`
	Error        *apiError `json:"error"`
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

type part struct {
	Text             *string `json:"text"`
	Thought          bool    `json:"thought"`
	ThoughtSignature string  `json:"thoughtSignature"`
	FunctionCall     *struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
}

// accumulator builds one reply from a full response or from stream chunks.
type accumulator struct {
	parts   []gollmiver.Part
	finish  string
	blocked bool // the prompt itself was blocked
	model   string
	usage   gollmiver.Usage
}

// add folds in a response or a stream chunk. It returns what the chunk
// added, for streaming.
func (a *accumulator) add(r response) (text, reasoning string, calls []gollmiver.ToolCall) {
	a.model = cmpOr(r.ModelVersion, a.model)
	if u := r.UsageMetadata; u != nil {
		a.usage = gollmiver.Usage{
			InputTokens:     u.PromptTokenCount,
			OutputTokens:    u.CandidatesTokenCount + u.ThoughtsTokenCount,
			TotalTokens:     u.TotalTokenCount,
			CacheReadTokens: u.CachedContentTokenCount,
			ReasoningTokens: u.ThoughtsTokenCount,
		}
	}
	if pf := r.PromptFeedback; pf != nil && pf.BlockReason != "" && len(r.Candidates) == 0 {
		a.finish, a.blocked = pf.BlockReason, true
	}
	if len(r.Candidates) == 0 {
		return
	}
	c := r.Candidates[0]
	a.finish = cmpOr(c.FinishReason, a.finish)
	for _, p := range c.Content.Parts {
		switch {
		case p.FunctionCall != nil:
			args := string(p.FunctionCall.Args)
			if args == "" || args == "null" {
				args = "{}"
			}
			call := gollmiver.ToolCall{
				ID:        cmpOr(p.FunctionCall.ID, localID()),
				Name:      p.FunctionCall.Name,
				Arguments: args,
				Signature: p.ThoughtSignature,
			}
			a.parts = append(a.parts, call)
			calls = append(calls, call)
		case p.Thought:
			t := deref(p.Text)
			reasoning += t
			a.appendReasoning(t, p.ThoughtSignature)
		case p.Text != nil:
			if p.ThoughtSignature != "" {
				a.parts = append(a.parts, gollmiver.ReasoningPart{Driver: Name, Signature: p.ThoughtSignature})
			}
			text += *p.Text
			a.appendText(*p.Text)
		}
	}
	return
}

// appendText merges streamed text into the last text part.
func (a *accumulator) appendText(t string) {
	if t == "" {
		return
	}
	if n := len(a.parts); n > 0 {
		if last, ok := a.parts[n-1].(gollmiver.TextPart); ok {
			a.parts[n-1] = gollmiver.TextPart{Text: last.Text + t}
			return
		}
	}
	a.parts = append(a.parts, gollmiver.TextPart{Text: t})
}

// appendReasoning merges streamed thought text into the last reasoning
// part, keeping the signature when it arrives.
func (a *accumulator) appendReasoning(t, sig string) {
	if n := len(a.parts); n > 0 {
		// Never merge across a signature: signed parts stay as they came.
		if last, ok := a.parts[n-1].(gollmiver.ReasoningPart); ok && last.Signature == "" && last.Text != "" {
			last.Text += t
			last.Signature = sig
			a.parts[n-1] = last
			return
		}
	}
	a.parts = append(a.parts, gollmiver.ReasoningPart{Driver: Name, Text: t, Signature: sig})
}

func (a *accumulator) response() *gollmiver.Response {
	msg := gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: a.parts}
	finish := finishReason(a.finish)
	if a.blocked {
		finish = gollmiver.FinishContentFilter
	}
	if finish == gollmiver.FinishStop && len(msg.ToolCalls()) > 0 {
		finish = gollmiver.FinishToolCalls
	}
	return &gollmiver.Response{
		Message:         msg,
		FinishReason:    finish,
		RawFinishReason: a.finish,
		Usage:           a.usage,
		Model:           a.model,
	}
}

func finishReason(s string) gollmiver.FinishReason {
	switch s {
	case "STOP":
		return gollmiver.FinishStop
	case "MAX_TOKENS", "CONTINUATION":
		return gollmiver.FinishLength
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII",
		"IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION":
		return gollmiver.FinishContentFilter
	default:
		return gollmiver.FinishOther
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Stream sends a streaming request and yields the reply as it arrives. See
// gollmiver.Stream for the rules it follows.
func (p *Provider) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	names := toolname.For(req)
	return names.Stream(gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		resp, wire, err := p.kit.Send(ctx, names.Wire(req), true)
		if err != nil {
			yield(gollmiver.Chunk{}, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		var acc accumulator
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
			if !ok {
				continue
			}
			var r response
			if err := json.Unmarshal(bytes.TrimSpace(data), &r); err != nil {
				yield(gollmiver.Chunk{}, p.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode stream event: %w", err)))
				return
			}
			if r.Error != nil {
				e := p.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("stream error"))
				e.Code, e.Message = r.Error.Status, r.Error.Message
				yield(gollmiver.Chunk{}, e)
				return
			}
			before := len(acc.parts)
			text, reasoning, _ := acc.add(r)
			if text != "" || reasoning != "" {
				if !yield(gollmiver.Chunk{Text: text, Reasoning: reasoning}, nil) {
					return
				}
			}
			idx := countCalls(acc.parts[:before])
			for _, pp := range acc.parts[before:] {
				c, ok := pp.(gollmiver.ToolCall)
				if !ok {
					continue
				}
				d := &gollmiver.ToolCallDelta{Index: idx, ID: c.ID, Name: c.Name, Arguments: c.Arguments}
				idx++
				if !yield(gollmiver.Chunk{ToolCall: d}, nil) {
					return
				}
			}
		}
		if err := sc.Err(); err != nil {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, err))
			return
		}
		if acc.finish == "" {
			yield(gollmiver.Chunk{}, p.kit.Fail(wire, resp.StatusCode, gollmiver.ErrIncompleteStream))
			return
		}
		r := acc.response()
		r.Wire = *wire
		yield(gollmiver.Chunk{Response: r}, nil)
	}))
}

func countCalls(parts []gollmiver.Part) int {
	n := 0
	for _, p := range parts {
		if _, ok := p.(gollmiver.ToolCall); ok {
			n++
		}
	}
	return n
}
