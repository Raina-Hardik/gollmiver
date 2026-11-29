package anthropic

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/agnisys/gollmiver"
)

// encode builds the request body. Only fields the caller set are included;
// Extra is merged last.
func encode(req gollmiver.Request, spec gollmiver.ModelSpec, stream bool) (map[string]any, error) {
	system, msgs, err := encodeMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": req.Model, "max_tokens": *req.MaxTokens, "messages": msgs}
	if system != nil {
		body["system"] = system
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object"} // the API requires one
			}
			tool := map[string]any{"name": t.Name, "input_schema": schema}
			if t.Description != "" {
				tool["description"] = t.Description
			}
			tools[i] = tool
		}
		body["tools"] = tools
	}
	if tc := req.ToolChoice; tc != nil {
		switch tc.Mode {
		case gollmiver.ToolChoiceAuto, gollmiver.ToolChoiceNone:
			body["tool_choice"] = map[string]any{"type": string(tc.Mode)}
		case gollmiver.ToolChoiceRequired:
			body["tool_choice"] = map[string]any{"type": "any"}
		case gollmiver.ToolChoiceTool:
			body["tool_choice"] = map[string]any{"type": "tool", "name": tc.Name}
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
	if req.Stop != nil {
		body["stop_sequences"] = req.Stop
	}

	outputConfig := map[string]any{}
	if rf := req.ResponseFormat; rf != nil {
		outputConfig["format"] = map[string]any{"type": "json_schema", "schema": rf.Schema}
	}
	if r := req.Reasoning; r != nil {
		if err := encodeReasoning(r, spec, body, outputConfig); err != nil {
			return nil, err
		}
	}
	if len(outputConfig) > 0 {
		body["output_config"] = outputConfig
	}
	if stream {
		body["stream"] = true
	}
	maps.Copy(body, req.Extra)
	return body, nil
}

// encodeReasoning maps effort and budget onto the model's reasoning style.
func encodeReasoning(r *gollmiver.ReasoningConfig, spec gollmiver.ModelSpec, body, outputConfig map[string]any) error {
	style := spec.ReasoningStyle
	switch {
	case r.Effort == "none":
		if style == "always" {
			return fmt.Errorf("%w: this model cannot turn thinking off", gollmiver.ErrUnsupported)
		}
		body["thinking"] = map[string]any{"type": "disabled"}
	case r.Effort != "":
		if style == "budget" && len(spec.ReasoningEfforts) == 0 {
			return fmt.Errorf("%w: reasoning effort on a budget-only model; set BudgetTokens", gollmiver.ErrUnsupported)
		}
		outputConfig["effort"] = r.Effort
	}
	if r.BudgetTokens != nil {
		if style != "budget" && style != "adaptive+budget" {
			return fmt.Errorf("%w: thinking budget on an adaptive-only model; use reasoning effort", gollmiver.ErrUnsupported)
		}
		body["thinking"] = map[string]any{"type": "enabled", "budget_tokens": *r.BudgetTokens}
	}
	return nil
}

// encodeMessages splits leading system messages into the system field and
// converts the rest. Tool results become tool_result blocks in a user
// message; consecutive user and tool messages share one user message.
func encodeMessages(in []gollmiver.Message) (system any, out []map[string]any, err error) {
	i := 0
	var sys []map[string]any
	for ; i < len(in) && in[i].Role == gollmiver.RoleSystem; i++ {
		if t := in[i].Text(); t != "" { // empty system text is a 400
			sys = append(sys, map[string]any{"type": "text", "text": t})
		}
	}
	switch len(sys) {
	case 0:
	case 1:
		system = sys[0]["text"]
	default:
		system = sys
	}

	for ; i < len(in); i++ {
		m := in[i]
		var role string
		var blocks []map[string]any
		switch m.Role {
		case gollmiver.RoleSystem:
			out = append(out, map[string]any{"role": "system", "content": m.Text()})
			continue
		case gollmiver.RoleTool:
			role = "user"
			blocks = []map[string]any{{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Text()}}
		case gollmiver.RoleUser, gollmiver.RoleAssistant:
			role = string(m.Role)
			if blocks, err = encodeParts(m.Role, m.Parts); err != nil {
				return nil, nil, fmt.Errorf("message %d: %w", i, err)
			}
		default:
			return nil, nil, fmt.Errorf("message %d: %w: role %q", i, gollmiver.ErrUnsupported, m.Role)
		}
		if len(blocks) == 0 {
			return nil, nil, fmt.Errorf("message %d: %w: a message with no content", i, gollmiver.ErrUnsupported)
		}
		if n := len(out); role == "user" && n > 0 && out[n-1]["role"] == "user" {
			prev := out[n-1]["content"].([]map[string]any)
			out[n-1]["content"] = append(prev, blocks...)
			continue
		}
		out = append(out, map[string]any{"role": role, "content": blocks})
	}
	return system, out, nil
}

func encodeParts(role gollmiver.Role, parts []gollmiver.Part) ([]map[string]any, error) {
	blocks := []map[string]any{}
	for _, part := range parts {
		switch pt := part.(type) {
		case gollmiver.TextPart:
			if pt.Text == "" {
				continue // empty text blocks are a 400
			}
			blocks = append(blocks, map[string]any{"type": "text", "text": pt.Text})
		case gollmiver.ImagePart:
			var src map[string]any
			if pt.URL != "" {
				src = map[string]any{"type": "url", "url": pt.URL}
			} else {
				if pt.MediaType == "" {
					return nil, fmt.Errorf("image has data but no media type")
				}
				src = map[string]any{"type": "base64", "media_type": pt.MediaType, "data": base64.StdEncoding.EncodeToString(pt.Data)}
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": src})
		case gollmiver.ReasoningPart:
			// Thinking goes back unchanged, and only to Anthropic.
			switch {
			case pt.Driver != Name:
			case pt.Data != "":
				blocks = append(blocks, map[string]any{"type": "redacted_thinking", "data": pt.Data})
			default:
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": pt.Text, "signature": pt.Signature})
			}
		case gollmiver.ToolCall:
			if role != gollmiver.RoleAssistant {
				return nil, fmt.Errorf("%w: tool call in a %s message", gollmiver.ErrUnsupported, role)
			}
			input := json.RawMessage(pt.Arguments)
			if pt.Arguments == "" {
				input = json.RawMessage("{}")
			}
			if !json.Valid(input) {
				return nil, fmt.Errorf("tool call %s: arguments are not valid JSON", pt.ID)
			}
			blocks = append(blocks, map[string]any{"type": "tool_use", "id": pt.ID, "name": pt.Name, "input": input})
		default:
			return nil, fmt.Errorf("%w: part type %T", gollmiver.ErrUnsupported, part)
		}
	}
	return blocks, nil
}

// Reply shapes.

type message struct {
	Type       string    `json:"type"`
	Model      string    `json:"model"`
	Content    []block   `json:"content"`
	StopReason string    `json:"stop_reason"`
	Usage      usage     `json:"usage"`
	Error      *apiError `json:"error"`
}

type apiError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type usage struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	CacheCreationTokens int `json:"cache_creation_input_tokens"`
	CacheReadTokens     int `json:"cache_read_input_tokens"`
}

// toUsage reports InputTokens as the whole prompt, cached parts included,
// to match other providers.
func (u usage) toUsage() gollmiver.Usage {
	in := u.InputTokens + u.CacheCreationTokens + u.CacheReadTokens
	return gollmiver.Usage{
		InputTokens:      in,
		OutputTokens:     u.OutputTokens,
		TotalTokens:      in + u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheCreationTokens,
	}
}

// part converts a reply block. Block types gollmiver doesn't model yet
// (server tools, for example) return nil.
func (b block) part() gollmiver.Part {
	switch b.Type {
	case "text":
		return gollmiver.TextPart{Text: b.Text}
	case "thinking":
		return gollmiver.ReasoningPart{Driver: Name, Text: b.Thinking, Signature: b.Signature}
	case "redacted_thinking":
		return gollmiver.ReasoningPart{Driver: Name, Data: b.Data}
	case "tool_use":
		return gollmiver.ToolCall{ID: b.ID, Name: b.Name, Arguments: string(b.Input)}
	}
	return nil
}

func (m message) response() *gollmiver.Response {
	msg := gollmiver.Message{Role: gollmiver.RoleAssistant}
	for _, b := range m.Content {
		if p := b.part(); p != nil {
			msg.Parts = append(msg.Parts, p)
		}
	}
	return &gollmiver.Response{
		Message:         msg,
		FinishReason:    finishReason(m.StopReason),
		RawFinishReason: m.StopReason,
		Usage:           m.Usage.toUsage(),
		Model:           m.Model,
	}
}

func finishReason(s string) gollmiver.FinishReason {
	switch s {
	case "end_turn", "stop_sequence":
		return gollmiver.FinishStop
	case "max_tokens", "model_context_window_exceeded":
		return gollmiver.FinishLength
	case "tool_use":
		return gollmiver.FinishToolCalls
	case "refusal":
		return gollmiver.FinishContentFilter
	default:
		return gollmiver.FinishOther
	}
}
