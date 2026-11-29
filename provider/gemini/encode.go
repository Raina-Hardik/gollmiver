package gemini

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/agnisys/gollmiver"
)

// encode builds the request body. "model" is included for the URL and
// removed before sending. Only fields the caller set are included; Extra is
// merged last.
func encode(req gollmiver.Request, spec gollmiver.ModelSpec) (map[string]any, error) {
	// Gemini 3 and later (level-style models) take call ids and require
	// signatures on calls; Gemini 2.5 rejects ids.
	gen3 := spec.ReasoningStyle != "budget"
	system, contents, err := encodeContents(req.Messages, gen3)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": req.Model, "contents": contents}
	if system != nil {
		body["systemInstruction"] = system
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			d := map[string]any{"name": t.Name}
			if t.Description != "" {
				d["description"] = t.Description
			}
			if t.Parameters != nil {
				d["parametersJsonSchema"] = t.Parameters
			}
			decls[i] = d
		}
		body["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}
	if tc := req.ToolChoice; tc != nil {
		fc := map[string]any{}
		switch tc.Mode {
		case gollmiver.ToolChoiceAuto:
			fc["mode"] = "AUTO"
		case gollmiver.ToolChoiceNone:
			fc["mode"] = "NONE"
		case gollmiver.ToolChoiceRequired:
			fc["mode"] = "ANY"
		case gollmiver.ToolChoiceTool:
			fc["mode"], fc["allowedFunctionNames"] = "ANY", []string{tc.Name}
		default:
			return nil, fmt.Errorf("%w: tool choice mode %q", gollmiver.ErrUnsupported, tc.Mode)
		}
		body["toolConfig"] = map[string]any{"functionCallingConfig": fc}
	}

	gen := map[string]any{}
	if req.Temperature != nil {
		gen["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		gen["topP"] = *req.TopP
	}
	if req.MaxTokens != nil {
		gen["maxOutputTokens"] = *req.MaxTokens
	}
	if req.Seed != nil {
		gen["seed"] = *req.Seed
	}
	if req.Stop != nil {
		gen["stopSequences"] = req.Stop
	}
	if rf := req.ResponseFormat; rf != nil {
		gen["responseMimeType"] = "application/json"
		if rf.Schema != nil {
			gen["responseJsonSchema"] = rf.Schema
		}
	}
	if r := req.Reasoning; r != nil {
		tc, err := thinkingConfig(r, spec)
		if err != nil {
			return nil, err
		}
		if tc != nil {
			gen["thinkingConfig"] = tc
		}
	}
	if len(gen) > 0 {
		body["generationConfig"] = gen
	}
	maps.Copy(body, req.Extra)
	return body, nil
}

// encodeContents turns leading system messages into systemInstruction and
// the rest into contents. Tool results become functionResponse parts in a
// user turn; consecutive user turns are merged.
func encodeContents(in []gollmiver.Message, gen3 bool) (system map[string]any, out []map[string]any, err error) {
	i := 0
	var sys []map[string]any
	for ; i < len(in) && in[i].Role == gollmiver.RoleSystem; i++ {
		sys = append(sys, map[string]any{"text": in[i].Text()})
	}
	if len(sys) > 0 {
		system = map[string]any{"parts": sys}
	}

	// Gemini names the function in each response; find it from the call.
	callNames := map[string]string{}
	for _, m := range in {
		for _, c := range m.ToolCalls() {
			callNames[c.ID] = c.Name
		}
	}

	for ; i < len(in); i++ {
		m := in[i]
		var role string
		var parts []map[string]any
		switch m.Role {
		case gollmiver.RoleUser:
			role = "user"
			if parts, err = encodeParts(m, gen3); err != nil {
				return nil, nil, fmt.Errorf("message %d: %w", i, err)
			}
		case gollmiver.RoleAssistant:
			role = "model"
			if parts, err = encodeParts(m, gen3); err != nil {
				return nil, nil, fmt.Errorf("message %d: %w", i, err)
			}
		case gollmiver.RoleTool:
			role = "user"
			name := cmpOr(m.Name, callNames[m.ToolCallID])
			if name == "" {
				return nil, nil, fmt.Errorf("message %d: tool result %q matches no tool call", i, m.ToolCallID)
			}
			fr := map[string]any{"name": name, "response": toolResponse(m.Text())}
			if gen3 && m.ToolCallID != "" && !strings.HasPrefix(m.ToolCallID, localIDPrefix) {
				fr["id"] = m.ToolCallID
			}
			parts = []map[string]any{{"functionResponse": fr}}
		default:
			return nil, nil, fmt.Errorf("message %d: %w: role %q mid-conversation", i, gollmiver.ErrUnsupported, m.Role)
		}
		if n := len(out); n > 0 && out[n-1]["role"] == role && role == "user" {
			out[n-1]["parts"] = append(out[n-1]["parts"].([]map[string]any), parts...)
			continue
		}
		out = append(out, map[string]any{"role": role, "parts": parts})
	}
	return system, out, nil
}

// thinkingConfig maps reasoning settings to the model's style: named
// levels (Gemini 3 and later) or a token budget (Gemini 2.5). Gemini
// rejects a request that sets both.
func thinkingConfig(r *gollmiver.ReasoningConfig, spec gollmiver.ModelSpec) (map[string]any, error) {
	if r.BudgetTokens != nil && r.Effort != "" {
		return nil, fmt.Errorf("%w: Gemini takes a reasoning effort or a budget, not both", gollmiver.ErrUnsupported)
	}
	switch {
	case r.BudgetTokens != nil:
		return map[string]any{"thinkingBudget": *r.BudgetTokens}, nil
	case r.Effort == "":
		return nil, nil
	case spec.ReasoningStyle == "budget":
		if r.Effort == "none" {
			return map[string]any{"thinkingBudget": 0}, nil
		}
		return nil, fmt.Errorf("%w: effort %q on a budget-based model; set BudgetTokens", gollmiver.ErrUnsupported, r.Effort)
	case r.Effort == "none":
		return nil, fmt.Errorf("%w: this model cannot turn thinking off; the lowest effort is \"minimal\"", gollmiver.ErrUnsupported)
	default:
		return map[string]any{"thinkingLevel": strings.ToUpper(r.Effort)}, nil
	}
}

// toolResponse wraps a tool's output as the object Gemini expects: a JSON
// object as is, anything else under "result".
func toolResponse(text string) any {
	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) == nil {
		return obj
	}
	return map[string]any{"result": text}
}

func encodeParts(m gollmiver.Message, gen3 bool) ([]map[string]any, error) {
	parts := []map[string]any{}
	pendingSig := "" // a text signature, carried to the next text part
	flush := func() {
		if pendingSig != "" {
			parts = append(parts, map[string]any{"text": "", "thoughtSignature": pendingSig})
			pendingSig = ""
		}
	}
	firstCall := true
	for _, part := range m.Parts {
		if _, text := part.(gollmiver.TextPart); !text {
			if r, ok := part.(gollmiver.ReasoningPart); !ok || r.Text != "" || r.Driver != Name {
				flush()
			}
		}
		switch pt := part.(type) {
		case gollmiver.TextPart:
			p := map[string]any{"text": pt.Text}
			if pendingSig != "" {
				p["thoughtSignature"], pendingSig = pendingSig, ""
			}
			parts = append(parts, p)
		case gollmiver.ImagePart:
			if pt.URL != "" {
				fd := map[string]any{"fileUri": pt.URL}
				if pt.MediaType != "" {
					fd["mimeType"] = pt.MediaType
				}
				parts = append(parts, map[string]any{"fileData": fd})
				continue
			}
			if pt.MediaType == "" {
				return nil, fmt.Errorf("image has data but no media type")
			}
			parts = append(parts, map[string]any{"inlineData": map[string]any{
				"mimeType": pt.MediaType, "data": base64.StdEncoding.EncodeToString(pt.Data),
			}})
		case gollmiver.ReasoningPart:
			switch {
			case pt.Driver != Name:
			case pt.Text != "":
				p := map[string]any{"text": pt.Text, "thought": true}
				if pt.Signature != "" {
					p["thoughtSignature"] = pt.Signature
				}
				parts = append(parts, p)
			case pt.Signature != "":
				pendingSig = pt.Signature
			}
		case gollmiver.ToolCall:
			if m.Role != gollmiver.RoleAssistant {
				return nil, fmt.Errorf("%w: tool call in a %s message", gollmiver.ErrUnsupported, m.Role)
			}
			var args any = map[string]any{}
			if pt.Arguments != "" {
				if err := json.Unmarshal([]byte(pt.Arguments), &args); err != nil {
					return nil, fmt.Errorf("tool call %s: arguments are not valid JSON", pt.ID)
				}
			}
			fc := map[string]any{"name": pt.Name, "args": args}
			if gen3 && pt.ID != "" && !strings.HasPrefix(pt.ID, localIDPrefix) {
				fc["id"] = pt.ID
			}
			p := map[string]any{"functionCall": fc}
			switch {
			case pt.Signature != "":
				p["thoughtSignature"] = pt.Signature
			case firstCall && gen3:
				// Gemini 3 and later require a signature on the first call
				// of a turn. History from another provider has none; this
				// documented placeholder skips the check.
				p["thoughtSignature"] = skipSignature
			}
			firstCall = false
			parts = append(parts, p)
		default:
			return nil, fmt.Errorf("%w: part type %T", gollmiver.ErrUnsupported, part)
		}
	}
	flush() // a signature with no text after it goes back on an empty text part
	return parts, nil
}

// skipSignature is Gemini's documented placeholder for a function call
// whose thought signature is unknown. Signatures are bytes, so the value
// goes on the wire base64-encoded.
var skipSignature = base64.StdEncoding.EncodeToString([]byte("skip_thought_signature_validator"))

// localIDPrefix marks tool call IDs gollmiver made up because Gemini sent
// none. They are not sent back.
const localIDPrefix = "gollmiver-"

func localID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return localIDPrefix + hex.EncodeToString(b[:])
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
