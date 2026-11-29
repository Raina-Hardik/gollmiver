package anthropic_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/anthropic"
)

const recordModel = "claude-haiku-5-5"

var suite = conformance.Suite{
	Dir: "testdata/recorded",
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		return newAnthropic(t, gollmiver.Config{Model: recordModel, APIKey: record.Key(t, "ANTHROPIC_API_KEY"), HTTPClient: client})
	},
	Offline: func(t *testing.T, baseURL string) gollmiver.Provider {
		return newAnthropic(t, gollmiver.Config{BaseURL: baseURL, Model: recordModel})
	},
	Extra: []conformance.Scenario{
		// Thinking blocks, signatures included, must survive the round
		// trip: the API rejects edited history. Haiku answers these
		// without thinking, so they use Sonnet.
		{Name: "thinking_roundtrip", Steps: thinkingRoundTrip(false), Check: conformance.WantText},
		// Same, with the first reply rebuilt from stream fragments.
		{Name: "stream_thinking_roundtrip", Steps: thinkingRoundTrip(true), Check: conformance.WantText},
	},
}

func newAnthropic(t *testing.T, cfg gollmiver.Config) gollmiver.Provider {
	t.Helper()
	p, err := anthropic.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecord(t *testing.T)   { suite.Record(t) }
func TestRecorded(t *testing.T) { suite.Replay(t) }

func thinkingRoundTrip(stream bool) func(gollmiver.Provider) (*gollmiver.Response, error) {
	return func(p gollmiver.Provider) (*gollmiver.Response, error) {
		req := conformance.AskWeather()
		req.Model = "claude-sonnet-5-5"
		req.Messages[0] = gollmiver.User("I'm choosing between a jacket and a t-shirt for an evening walk in Paris. " +
			"Before calling any tool, think through which weather facts would change the answer. " +
			"Then check the weather with the tool and recommend one.")
		req.MaxTokens = new(4096)
		req.Reasoning = &gollmiver.ReasoningConfig{Effort: "high"}
		req.Extra = map[string]any{"thinking": map[string]any{"type": "adaptive", "display": "summarized"}}
		return conformance.ToolRoundTrip(p, req, stream, func(first *gollmiver.Response) error {
			for _, part := range first.Message.Parts {
				if r, ok := part.(gollmiver.ReasoningPart); ok && r.Signature != "" {
					return nil
				}
			}
			return errors.New("first reply has no signed thinking block")
		})
	}
}
