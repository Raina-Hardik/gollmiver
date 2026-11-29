package openaicompat

import (
	"encoding/base64"
	"fmt"
	"maps"
	"strings"

	"github.com/agnisys/gollmiver"
)

// encode builds the request body. Only fields the caller set are included;
// Extra is merged last.
func (p *Provider) encode(req gollmiver.Request, stream bool) (map[string]any, error) {
	msgs := make([]map[string]any, 0, len(req.Messages))
	for i, m := range req.Messages {
		wm, err := p.encodeMessage(m)
		if err != nil {
			return nil, fmt.Errorf("message %d: %w", i, err)
		}
		msgs = append(msgs, wm)
	}
	body := map[string]any{"model": req.Model, "messages": msgs}

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			fn := map[string]any{"name": t.Name}
			if t.Description != "" {
				fn["description"] = t.Description
			}
			if t.Parameters != nil {
				fn["parameters"] = t.Parameters
			}
			tools[i] = map[string]any{"type": "function", "function": fn}
		}
		body["tools"] = tools
	}
	// A tool choice without tools is rejected by OpenAI; with nothing to
	// choose, it means nothing.
	if tc := req.ToolChoice; tc != nil && len(req.Tools) > 0 {
		switch tc.Mode {
		case gollmiver.ToolChoiceAuto, gollmiver.ToolChoiceNone, gollmiver.ToolChoiceRequired:
			body["tool_choice"] = string(tc.Mode)
		case gollmiver.ToolChoiceTool:
			body["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": tc.Name}}
		default:
			return nil, fmt.Errorf("%w: tool choice mode %q", gollmiver.ErrUnsupported, tc.Mode)
		}
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		body["top_p"] = *req.TopP
	}
	if req.MaxTokens != nil {
		body[cmpOr(p.dialect.MaxTokensField, "max_tokens")] = *req.MaxTokens
	}
	if req.Seed != nil {
		body["seed"] = *req.Seed
	}
	if req.Stop != nil {
		body["stop"] = req.Stop
	}
	if rf := req.ResponseFormat; rf != nil {
		if rf.Schema == nil {
			body["response_format"] = map[string]any{"type": "json_object"}
		} else {
			js := map[string]any{"name": cmpOr(rf.Name, "response"), "schema": rf.Schema}
			if rf.Strict {
				js["strict"] = true
			}
			body["response_format"] = map[string]any{"type": "json_schema", "json_schema": js}
		}
	}
	if r := req.Reasoning; r != nil {
		if r.BudgetTokens != nil {
			return nil, fmt.Errorf("%w: reasoning budget tokens", gollmiver.ErrUnsupported)
		}
		if r.Effort != "" {
			body["reasoning_effort"] = r.Effort
		}
	}
	if stream {
		body["stream"] = true
		if !p.dialect.NoStreamUsage {
			body["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	maps.Copy(body, req.Extra)
	return body, nil
}

func (p *Provider) encodeMessage(m gollmiver.Message) (map[string]any, error) {
	wm := map[string]any{"role": string(m.Role)}
	if m.Name != "" {
		wm["name"] = m.Name
	}
	if m.ToolCallID != "" {
		wm["tool_call_id"] = m.ToolCallID
	}

	var parts, calls []map[string]any
	var text, reasoning string
	onlyText := true
	for _, part := range m.Parts {
		switch pt := part.(type) {
		case gollmiver.TextPart:
			text += pt.Text
			parts = append(parts, map[string]any{"type": "text", "text": pt.Text})
		case gollmiver.ImagePart:
			url := pt.URL
			if url == "" {
				if pt.MediaType == "" {
					return nil, fmt.Errorf("image has data but no media type")
				}
				url = "data:" + pt.MediaType + ";base64," + base64.StdEncoding.EncodeToString(pt.Data)
			}
			img := map[string]any{"url": url}
			if pt.Detail != "" {
				img["detail"] = pt.Detail
			}
			parts = append(parts, map[string]any{"type": "image_url", "image_url": img})
			onlyText = false
		case gollmiver.ToolCall:
			if m.Role != gollmiver.RoleAssistant {
				return nil, fmt.Errorf("%w: tool call in a %s message", gollmiver.ErrUnsupported, m.Role)
			}
			calls = append(calls, map[string]any{
				"id":       pt.ID,
				"type":     "function",
				"function": map[string]any{"name": pt.Name, "arguments": pt.Arguments},
			})
		case gollmiver.ReasoningPart:
			// Reasoning goes back only to the driver that produced it, and
			// only if this provider wants it.
			if p.dialect.SendReasoning && pt.Driver == p.dialect.Driver {
				reasoning += pt.Text
			}
		default:
			return nil, fmt.Errorf("%w: part type %T", gollmiver.ErrUnsupported, part)
		}
	}
	switch {
	case onlyText && len(parts) > 0:
		wm["content"] = text
	case len(parts) > 0:
		wm["content"] = parts
	case len(calls) == 0:
		wm["content"] = ""
	}
	if reasoning != "" {
		wm["reasoning_content"] = reasoning
	}

	if len(calls) > 0 {
		wm["tool_calls"] = calls
	}
	return wm, nil
}

// Reply shapes.

type chatResponse struct {
	Model   string    `json:"model"`
	Choices []choice  `json:"choices"`
	Usage   *usage    `json:"usage"`
	Error   *apiError `json:"error"`
}

type choice struct {
	Index        int       `json:"index"`
	Message      wireMsg   `json:"message"`
	Delta        wireMsg   `json:"delta"`
	FinishReason string    `json:"finish_reason"`
	Error        *apiError `json:"error"`
}

// choiceError finds an error reported inside a 200 reply's choices
// (OpenRouter does this).
func (r chatResponse) choiceError() *apiError {
	for _, c := range r.Choices {
		if c.Error != nil {
			return c.Error
		}
		if c.FinishReason == "error" || c.FinishReason == "abort" {
			return &apiError{Message: "the provider ended the reply with finish_reason " + c.FinishReason, Type: c.FinishReason}
		}
	}
	return nil
}

type wireMsg struct {
	Content          *string    `json:"content"`
	ReasoningContent string     `json:"reasoning_content"`
	Reasoning        string     `json:"reasoning"`
	ToolCalls        []wireCall `json:"tool_calls"`
}

type wireCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u *usage) toUsage() gollmiver.Usage {
	if u == nil {
		return gollmiver.Usage{}
	}
	return gollmiver.Usage{
		InputTokens:     u.PromptTokens,
		OutputTokens:    u.CompletionTokens,
		TotalTokens:     u.TotalTokens,
		CacheReadTokens: u.PromptDetails.CachedTokens,
		ReasoningTokens: u.CompletionDetails.ReasoningTokens,
	}
}

func (p *Provider) decode(r chatResponse) (*gollmiver.Response, error) {
	if len(r.Choices) == 0 {
		return nil, errNoChoices
	}
	c := r.Choices[0]
	var text string
	if c.Message.Content != nil {
		text = *c.Message.Content
	}
	calls := make([]gollmiver.ToolCall, len(c.Message.ToolCalls))
	for i, tc := range c.Message.ToolCalls {
		calls[i] = gollmiver.ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments}
	}
	return p.response(r.Model, text, cmpOr(c.Message.ReasoningContent, c.Message.Reasoning), calls, c.FinishReason, r.Usage), nil
}

func (p *Provider) response(model, text, reasoning string, calls []gollmiver.ToolCall, finish string, u *usage) *gollmiver.Response {
	if p.dialect.ThinkTags && reasoning == "" {
		reasoning, text = splitThink(text)
	}
	msg := gollmiver.Message{Role: gollmiver.RoleAssistant}
	if reasoning != "" {
		msg.Parts = append(msg.Parts, gollmiver.ReasoningPart{Driver: p.dialect.Driver, Text: reasoning})
	}
	if text != "" {
		msg.Parts = append(msg.Parts, gollmiver.TextPart{Text: text})
	}
	for _, c := range calls {
		msg.Parts = append(msg.Parts, c)
	}
	fr := finishReason(finish)
	if fr == gollmiver.FinishStop && len(calls) > 0 {
		fr = gollmiver.FinishToolCalls // some servers say "stop" with tool calls
	}
	return &gollmiver.Response{
		Message:         msg,
		FinishReason:    fr,
		RawFinishReason: finish,
		Usage:           u.toUsage(),
		Model:           model,
	}
}

func finishReason(s string) gollmiver.FinishReason {
	switch s {
	case "stop", "end_turn", "stop_sequence":
		return gollmiver.FinishStop
	case "length", "max_tokens":
		return gollmiver.FinishLength
	case "tool_calls", "function_call":
		return gollmiver.FinishToolCalls
	case "content_filter":
		return gollmiver.FinishContentFilter
	default:
		return gollmiver.FinishOther
	}
}

// splitThink separates a leading <think>...</think> block from text.
func splitThink(text string) (reasoning, rest string) {
	t := strings.TrimLeft(text, " \n")
	if !strings.HasPrefix(t, "<think>") {
		return "", text
	}
	inner, after, ok := strings.Cut(t[len("<think>"):], "</think>")
	if !ok {
		return strings.TrimSpace(inner), ""
	}
	return strings.TrimSpace(inner), strings.TrimLeft(after, " \n")
}
