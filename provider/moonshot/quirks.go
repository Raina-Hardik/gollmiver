package moonshot

import (
	"github.com/agnisys/gollmiver"
)

// Kimi models fix their sampling: temperature is 1 with thinking on and 0.6
// with thinking off, and top_p is 0.95 (probed 2026-11-30). Thinking is off
// when the request sets reasoning effort "none".
const (
	thinkingTemperature = 1.0
	plainTemperature    = 0.6
	fixedTopP           = 0.95
)

func init() {
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "moonshot-fixed-sampling", Fallback: true, Before: fixedSampling})
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "moonshot-no-forced-tool-choice-when-thinking", Fallback: true, Before: noForcedToolChoiceWhenThinking})
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "moonshot-reasoning-placeholder", Before: reasoningPlaceholder})
}

func thinkingOff(req *gollmiver.Request) bool {
	if req.Reasoning != nil && req.Reasoning.Effort == "none" {
		return true
	}
	if t, ok := req.Extra["thinking"].(map[string]any); ok && t["type"] == "disabled" {
		return true
	}
	return false
}

// fixedSampling moves temperature and top_p to the only values the model
// accepts. Values that already match pass untouched.
func fixedSampling(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	want, mode := thinkingTemperature, "on"
	if thinkingOff(req) {
		want, mode = plainTemperature, "off"
	}
	var adj []gollmiver.Adjustment
	if req.Temperature != nil && *req.Temperature != want {
		adj = append(adj, gollmiver.Adjustment{Param: "temperature", From: *req.Temperature, To: want,
			Reason: "the model accepts only this temperature with thinking " + mode})
		req.Temperature = new(want)
	}
	if req.TopP != nil && *req.TopP != fixedTopP {
		adj = append(adj, gollmiver.Adjustment{Param: "top_p", From: *req.TopP, To: fixedTopP,
			Reason: "the model accepts only top_p 0.95"})
		req.TopP = new(fixedTopP)
	}
	return adj
}

// noForcedToolChoiceWhenThinking turns a forced tool choice into auto when
// thinking is on, which the API requires.
func noForcedToolChoiceWhenThinking(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	tc := req.ToolChoice
	if tc == nil || thinkingOff(req) || (tc.Mode != gollmiver.ToolChoiceRequired && tc.Mode != gollmiver.ToolChoiceTool) {
		return nil
	}
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceAuto}
	return []gollmiver.Adjustment{{Param: "tool_choice", From: string(tc.Mode), To: "auto",
		Reason: "forced tool choice is not allowed with thinking on"}}
}

// reasoningPlaceholder gives assistant tool-call turns that carry no Kimi
// reasoning (e.g. history from another provider) a blank reasoning_content,
// which always-thinking models require. The caller's meaning is unchanged.
func reasoningPlaceholder(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	var msgs []gollmiver.Message
	n := 0
	for i, m := range req.Messages {
		if m.Role != gollmiver.RoleAssistant || len(m.ToolCalls()) == 0 || hasReasoning(m) {
			continue
		}
		if msgs == nil {
			msgs = append([]gollmiver.Message(nil), req.Messages...)
		}
		parts := append([]gollmiver.Part{gollmiver.ReasoningPart{Driver: Name, Text: " "}}, m.Parts...)
		msgs[i].Parts = parts
		n++
	}
	if n == 0 {
		return nil
	}
	req.Messages = msgs
	return []gollmiver.Adjustment{{Param: "messages", To: n,
		Reason: "the model requires reasoning_content on assistant tool-call turns"}}
}

func hasReasoning(m gollmiver.Message) bool {
	for _, p := range m.Parts {
		if r, ok := p.(gollmiver.ReasoningPart); ok && r.Driver == Name {
			return true
		}
	}
	return false
}
