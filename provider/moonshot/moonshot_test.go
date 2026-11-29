package moonshot_test

import (
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/moonshot"
)

const recordModel = "kimi-k2.6"

var suite = conformance.Suite{
	Dir: "testdata/recorded",
	// Neither json_schema nor json_object is enforced: kimi-k2.6 wrapped
	// its JSON in a markdown fence for both (recorded 2026-11-30).
	Skip: []string{"json"},
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		return newMoonshot(t, gollmiver.Config{
			Model: recordModel, APIKey: record.Key(t, "MOONSHOT_API_KEY", "MOONSHOTAI_API_KEY"), HTTPClient: client,
		})
	},
	Offline: func(t *testing.T, baseURL string) gollmiver.Provider {
		return newMoonshot(t, gollmiver.Config{BaseURL: baseURL, Model: recordModel})
	},
}

func newMoonshot(t *testing.T, cfg gollmiver.Config) gollmiver.Provider {
	t.Helper()
	p, err := moonshot.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecord(t *testing.T)   { suite.Record(t) }
func TestRecorded(t *testing.T) { suite.Replay(t) }

func TestDefaults(t *testing.T) {
	s, err := gollmiver.Spec(moonshot.Name, "kimi-k3")
	if err != nil {
		t.Fatal(err)
	}
	if s.StructuredOutput != gollmiver.StructuredSchema || len(s.Quirks) != 4 {
		t.Errorf("spec = %+v", s)
	}
}

func TestFixedSampling(t *testing.T) {
	s, _ := gollmiver.Spec(moonshot.Name, "kimi-k2.6")
	for _, tc := range []struct {
		name     string
		temp     float64
		effort   string
		fallback bool
		wantErr  bool
		wantTemp float64
	}{
		{"matching value passes, thinking on", 1, "", false, false, 1},
		{"matching value passes, thinking off", 0.6, "none", false, false, 0.6},
		{"mismatch refused", 0.6, "", false, true, 0},
		{"mismatch snapped under fallback", 0, "none", true, false, 0.6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := gollmiver.Request{Temperature: new(tc.temp)}
			if tc.effort != "" {
				req.Reasoning = &gollmiver.ReasoningConfig{Effort: tc.effort}
			}
			_, err := gollmiver.ApplyQuirks(&req, s, tc.fallback, slog.New(slog.DiscardHandler))
			if tc.wantErr {
				if !errors.Is(err, gollmiver.ErrUnsupported) {
					t.Errorf("err = %v, want ErrUnsupported", err)
				}
				return
			}
			if err != nil || *req.Temperature != tc.wantTemp {
				t.Errorf("temperature = %v, err = %v", *req.Temperature, err)
			}
		})
	}
}

func TestForcedToolChoiceOnlyWithThinking(t *testing.T) {
	s, _ := gollmiver.Spec(moonshot.Name, "kimi-k2.6")
	req := gollmiver.Request{ToolChoice: &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceRequired}, Reasoning: &gollmiver.ReasoningConfig{Effort: "none"}}
	if _, err := gollmiver.ApplyQuirks(&req, s, false, nil); err != nil {
		t.Errorf("thinking off: %v", err)
	}
	req.Reasoning = nil
	if _, err := gollmiver.ApplyQuirks(&req, s, false, nil); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("thinking on: err = %v", err)
	}
}

func TestReasoningPlaceholder(t *testing.T) {
	s, _ := gollmiver.Spec(moonshot.Name, "kimi-k2.7-code")
	asst := gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{gollmiver.ToolCall{ID: "a", Name: "f"}}}
	orig := []gollmiver.Message{gollmiver.User("hi"), asst, gollmiver.ToolResult("a", "ok")}
	req := gollmiver.Request{Messages: orig}
	adj, err := gollmiver.ApplyQuirks(&req, s, false, nil)
	if err != nil || len(adj) != 1 {
		t.Fatalf("adj = %+v, err = %v", adj, err)
	}
	if r, ok := req.Messages[1].Parts[0].(gollmiver.ReasoningPart); !ok || r.Driver != moonshot.Name || r.Text != " " {
		t.Errorf("parts = %+v", req.Messages[1].Parts)
	}
	if len(orig[1].Parts) != 1 {
		t.Error("the caller's messages were modified")
	}
}

func TestMoonshotV1(t *testing.T) {
	s, _ := gollmiver.Spec(moonshot.Name, "moonshot-v1-32k")
	if s.Reasoning || s.Vision || s.MaxOutputTokens != 32768 || s.MaxTemperature == nil {
		t.Errorf("spec = %+v", s)
	}
	req := gollmiver.Request{Temperature: new(1.4)}
	if _, err := gollmiver.ApplyQuirks(&req, s, true, slog.New(slog.DiscardHandler)); err != nil || *req.Temperature != 1.0 {
		t.Errorf("temperature = %v, err = %v", *req.Temperature, err)
	}
	if k, _ := gollmiver.Spec(moonshot.Name, "kimi-k2.6"); !k.Vision || k.MaxOutputTokens != 262144 {
		t.Errorf("kimi-k2.6 = %+v", k)
	}
}
