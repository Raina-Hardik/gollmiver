package anthropic

import (
	"fmt"

	"github.com/agnisys/gollmiver"
)

func init() {
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "anthropic-no-thinking-budget", Fallback: true, Before: noThinkingBudget})
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "anthropic-no-mid-system", Fallback: true, Before: noMidSystem})
}

// noThinkingBudget drops a thinking budget on models that only think
// adaptively (4.7 and later, the 5 family); effort controls depth there.
func noThinkingBudget(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	r := req.Reasoning
	if r == nil || r.BudgetTokens == nil {
		return nil
	}
	from := *r.BudgetTokens
	req.Reasoning = &gollmiver.ReasoningConfig{Effort: r.Effort}
	return []gollmiver.Adjustment{{Param: "thinking.budget_tokens", From: from,
		Reason: "the model thinks adaptively and rejects a budget; use reasoning effort"}}
}

// noMidSystem turns system messages after the first non-system message
// into user messages, for models older than 4.8 that reject them.
func noMidSystem(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	var msgs []gollmiver.Message
	n, leading := 0, true
	for i, m := range req.Messages {
		if m.Role != gollmiver.RoleSystem {
			leading = false
			continue
		}
		if leading {
			continue
		}
		if msgs == nil {
			msgs = append([]gollmiver.Message(nil), req.Messages...)
		}
		msgs[i] = gollmiver.Message{Role: gollmiver.RoleUser, Parts: m.Parts}
		n++
	}
	if n == 0 {
		return nil
	}
	req.Messages = msgs
	return []gollmiver.Adjustment{{Param: fmt.Sprintf("messages (%d)", n), From: "system", To: "user",
		Reason: "the model rejects mid-conversation system messages; sent as user messages"}}
}
