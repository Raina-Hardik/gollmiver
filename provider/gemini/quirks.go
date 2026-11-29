package gemini

import (
	"strings"

	"github.com/agnisys/gollmiver"
)

func init() {
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "gemini-signature-retry", Recover: signatureRetry})
}

// signatureRetry resends with placeholder signatures when Gemini rejects
// the thought signatures in the history (e.g. ones minted for another
// account or backend). It runs only with fallback on.
func signatureRetry(req *gollmiver.Request, _ gollmiver.ModelSpec, rejected *gollmiver.Error) []gollmiver.Adjustment {
	msg := strings.ToLower(rejected.Message)
	if rejected.StatusCode != 400 || (!strings.Contains(msg, "thought signature") && !strings.Contains(msg, "thought_signature")) {
		return nil
	}
	msgs := append([]gollmiver.Message(nil), req.Messages...)
	n := 0
	for i, m := range msgs {
		if m.Role != gollmiver.RoleAssistant {
			continue
		}
		parts := make([]gollmiver.Part, 0, len(m.Parts))
		for _, p := range m.Parts {
			switch pt := p.(type) {
			case gollmiver.ToolCall:
				if pt.Signature != "" {
					pt.Signature, n = "", n+1 // the placeholder goes in at encoding
				}
				p = pt
			case gollmiver.ReasoningPart:
				if pt.Driver == Name && pt.Signature != "" && pt.Text == "" {
					n++
					continue // a bare signature carries nothing else
				}
			}
			parts = append(parts, p)
		}
		msgs[i].Parts = parts
	}
	if n == 0 {
		return nil
	}
	req.Messages = msgs
	return []gollmiver.Adjustment{{Param: "thoughtSignature", From: n, To: "placeholder",
		Reason: "Gemini rejected the thought signatures in the history"}}
}
