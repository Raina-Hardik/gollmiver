package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/provider/anthropic"
)

// server answers every request with one fixture and keeps the last request.
type server struct {
	body   map[string]any
	header http.Header
	n      int
}

func serve(t *testing.T, fixture string) (*server, string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		s.n++
		s.header = r.Header.Clone()
		s.body = nil
		_ = json.NewDecoder(r.Body).Decode(&s.body)
		if strings.HasSuffix(fixture, ".sse") {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(ts.Close)
	return s, ts.URL
}

func provider(t *testing.T, url string, mod ...func(*gollmiver.Config)) gollmiver.Provider {
	t.Helper()
	cfg := gollmiver.Config{BaseURL: url, Model: "claude-test", APIKey: "sk-test", Logger: slog.New(slog.DiscardHandler)}
	for _, m := range mod {
		m(&cfg)
	}
	p, err := anthropic.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ask() gollmiver.Request {
	return gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}, MaxTokens: new(100)}
}

func TestUnsetFieldsAreNotSent(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	if _, err := provider(t, url).Complete(context.Background(), ask()); err != nil {
		t.Fatal(err)
	}
	if keys := slices.Sorted(maps.Keys(s.body)); !slices.Equal(keys, []string{"max_tokens", "messages", "model"}) {
		t.Errorf("body keys = %v", keys)
	}
	if s.header.Get("x-api-key") != "sk-test" || s.header.Get("anthropic-version") != anthropic.Version {
		t.Errorf("headers = %v", s.header)
	}
}

func TestMaxTokensRequired(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.MaxTokens = nil

	_, err := provider(t, url).Complete(context.Background(), req)
	if !errors.Is(err, gollmiver.ErrMissingParam) || s.n != 0 {
		t.Errorf("fallback off: err = %v, sent %d; want ErrMissingParam before sending", err, s.n)
	}

	if _, err := provider(t, url, func(c *gollmiver.Config) { c.Fallback = true }).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s.body["max_tokens"] != 128000.0 {
		t.Errorf("fallback: max_tokens = %v, want the model maximum", s.body["max_tokens"])
	}
}

func TestSamplingAndSeed(t *testing.T) {
	for _, field := range []string{"temperature", "top_p", "seed"} {
		t.Run(field, func(t *testing.T) {
			s, url := serve(t, "recorded/complete.json")
			req := ask()
			switch field {
			case "temperature":
				req.Temperature = new(0.2)
			case "top_p":
				req.TopP = new(0.9)
			case "seed":
				req.Seed = new(int64(1))
			}
			_, err := provider(t, url).Complete(context.Background(), req)
			if !errors.Is(err, gollmiver.ErrUnsupported) || s.n != 0 {
				t.Errorf("fallback off: err = %v; want ErrUnsupported before sending", err)
			}
			r, err := provider(t, url, func(c *gollmiver.Config) { c.Fallback = true }).Complete(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if _, sent := s.body[field]; sent || len(r.Wire.Adjustments) != 1 {
				t.Errorf("fallback: %s sent = %v, adjustments %+v", field, sent, r.Wire.Adjustments)
			}
		})
	}
}

func TestEncodeOptions(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Stop = []string{"END"}
	req.Tools = []gollmiver.Tool{{Name: "f"}}
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceRequired}
	req.ResponseFormat = &gollmiver.ResponseFormat{Schema: map[string]any{"type": "object"}}
	req.Reasoning = &gollmiver.ReasoningConfig{Effort: "low", BudgetTokens: new(2048)}
	req.MaxTokens = new(4096)
	if _, err := provider(t, url, func(c *gollmiver.Config) { c.Model = "claude-sonnet-4-6" }).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	b := s.body
	oc := b["output_config"].(map[string]any)
	if oc["effort"] != "low" || oc["format"].(map[string]any)["type"] != "json_schema" {
		t.Errorf("output_config = %v", oc)
	}
	if b["thinking"].(map[string]any)["budget_tokens"] != 2048.0 {
		t.Errorf("thinking = %v", b["thinking"])
	}
	if b["tool_choice"].(map[string]any)["type"] != "any" {
		t.Errorf("tool_choice = %v", b["tool_choice"])
	}
	tool := b["tools"].([]any)[0].(map[string]any)
	if tool["input_schema"] == nil || tool["description"] != nil {
		t.Errorf("tool = %v", tool)
	}
	if !slices.Equal(b["stop_sequences"].([]any), []any{"END"}) {
		t.Errorf("stop_sequences = %v", b["stop_sequences"])
	}
}

func TestJSONWithoutSchemaUnsupported(t *testing.T) {
	_, url := serve(t, "recorded/complete.json")
	req := ask()
	req.ResponseFormat = &gollmiver.ResponseFormat{}
	if _, err := provider(t, url).Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

func TestEncodeMessages(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Messages = []gollmiver.Message{
		gollmiver.System("be brief"),
		gollmiver.User("weather and time?"),
		{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
			gollmiver.ReasoningPart{Driver: anthropic.Name, Text: "t1", Signature: "sig"},
			gollmiver.ReasoningPart{Driver: "openai", Text: "not ours"},
			gollmiver.ToolCall{ID: "a", Name: "get_weather", Arguments: `{"city":"Paris"}`},
			gollmiver.ReasoningPart{Driver: anthropic.Name, Data: "opaque"},
			gollmiver.ToolCall{ID: "b", Name: "get_time"},
		}},
		gollmiver.ToolResult("a", "sunny"),
		gollmiver.ToolResult("b", "noon"),
		gollmiver.System("answer in one line"),
	}
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s.body["system"] != "be brief" {
		t.Errorf("system = %v", s.body["system"])
	}
	msgs := s.body["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want user, assistant, merged tool results, system", len(msgs))
	}
	var types []string
	for _, b := range msgs[1].(map[string]any)["content"].([]any) {
		types = append(types, b.(map[string]any)["type"].(string))
	}
	if !slices.Equal(types, []string{"thinking", "tool_use", "redacted_thinking", "tool_use"}) {
		t.Errorf("assistant blocks = %v, want order kept and other drivers' reasoning dropped", types)
	}
	blocks := msgs[1].(map[string]any)["content"].([]any)
	if in := blocks[3].(map[string]any)["input"]; in == nil {
		t.Error("empty arguments should become an empty object")
	}
	results := msgs[2].(map[string]any)["content"].([]any)
	if msgs[2].(map[string]any)["role"] != "user" || len(results) != 2 {
		t.Errorf("tool results = %v", msgs[2])
	}
	if m := msgs[3].(map[string]any); m["role"] != "system" || m["content"] != "answer in one line" {
		t.Errorf("mid-conversation system = %v", m)
	}
}

func TestInvalidToolArguments(t *testing.T) {
	_, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Messages = append(req.Messages, gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
		gollmiver.ToolCall{ID: "a", Name: "f", Arguments: `{"broken"`},
	}})
	if _, err := provider(t, url).Complete(context.Background(), req); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("err = %v", err)
	}
}

func TestStreamThinkingAndTools(t *testing.T) {
	_, url := serve(t, "thinking_tools.sse")
	var reasoning string
	var deltas []gollmiver.ToolCallDelta
	var final *gollmiver.Response
	for c, err := range provider(t, url).Stream(context.Background(), ask()) {
		if err != nil {
			t.Fatal(err)
		}
		reasoning += c.Reasoning
		if c.ToolCall != nil {
			deltas = append(deltas, *c.ToolCall)
		}
		final = c.Response
	}
	if reasoning != "Need weather." {
		t.Errorf("reasoning = %q", reasoning)
	}
	if len(deltas) != 4 || deltas[0].ID != "toolu_1" || deltas[3].Index != 1 || deltas[3].Name != "get_time" {
		t.Errorf("deltas = %+v", deltas)
	}
	want := []gollmiver.Part{
		gollmiver.ReasoningPart{Driver: anthropic.Name, Text: "Need weather.", Signature: "sig-A"},
		gollmiver.ToolCall{ID: "toolu_1", Name: "get_weather", Arguments: `{"city": "Paris"}`},
		gollmiver.ReasoningPart{Driver: anthropic.Name, Data: "opaque-B"},
		gollmiver.ToolCall{ID: "toolu_2", Name: "get_time", Arguments: `{}`},
	}
	if final == nil || !slices.Equal(final.Message.Parts, want) {
		t.Fatalf("parts = %#v", final.Message.Parts)
	}
	u := final.Usage
	if final.FinishReason != gollmiver.FinishToolCalls || u.InputTokens != 100 || u.CacheReadTokens != 90 || u.OutputTokens != 42 {
		t.Errorf("finish %q, usage %+v", final.FinishReason, u)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	_, url := serve(t, "stream_error.sse")
	_, err := gollmiver.Collect(provider(t, url).Stream(context.Background(), ask()))
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Code != "overloaded_error" || e.Message != "Overloaded" {
		t.Errorf("err = %v", err)
	}
}

func TestStreamCutOff(t *testing.T) {
	_, url := serve(t, "stream_cut.sse")
	if _, err := gollmiver.Collect(provider(t, url).Stream(context.Background(), ask())); !errors.Is(err, gollmiver.ErrIncompleteStream) {
		t.Errorf("err = %v, want ErrIncompleteStream", err)
	}
}

func TestRegistered(t *testing.T) {
	p, err := gollmiver.New(gollmiver.Config{Driver: anthropic.Name, Model: "claude-haiku-4-5"})
	if err != nil {
		t.Fatal(err)
	}
	if c := p.Capabilities(); !c.Tools || !c.Reasoning || c.StructuredOutput != gollmiver.StructuredStrict {
		t.Errorf("capabilities = %+v", c)
	}
	s, _ := gollmiver.Spec(anthropic.Name, "claude-haiku-4-5-20251001")
	if s.MaxOutputTokens != 64000 {
		t.Errorf("haiku 4.5 max output = %d", s.MaxOutputTokens)
	}
}

func TestToolCallOutsideAssistant(t *testing.T) {
	_, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Messages = []gollmiver.Message{{Role: gollmiver.RoleUser, Parts: []gollmiver.Part{gollmiver.ToolCall{ID: "a", Name: "f"}}}}
	if _, err := provider(t, url).Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

func TestForcedToolChoiceOnNewModels(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceRequired}
	sonnet := func(c *gollmiver.Config) { c.Model = "claude-sonnet-5-5" }
	if _, err := provider(t, url, sonnet).Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) || s.n != 0 {
		t.Errorf("fallback off: err = %v", err)
	}
	if _, err := provider(t, url, sonnet, func(c *gollmiver.Config) { c.Fallback = true }).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s.body["tool_choice"].(map[string]any)["type"] != "auto" {
		t.Errorf("tool_choice = %v, want auto", s.body["tool_choice"])
	}
	if _, err := provider(t, url, func(c *gollmiver.Config) { c.Model = "claude-opus-5" }).Complete(context.Background(), req); err != nil {
		t.Errorf("opus 5 accepts forced tool choice: %v", err)
	}
}

func TestReasoningByModel(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		r           gollmiver.ReasoningConfig
		fallback    bool
		wantErr     bool
		check       func(body map[string]any) bool
	}{
		{"none disables thinking", "claude-opus-4-8", gollmiver.ReasoningConfig{Effort: "none"}, false, false,
			func(b map[string]any) bool {
				return b["thinking"].(map[string]any)["type"] == "disabled" && b["output_config"] == nil
			}},
		{"none on always-on is refused", "claude-opus-5-5", gollmiver.ReasoningConfig{Effort: "none"}, false, true, nil},
		{"none on always-on dropped under fallback", "claude-opus-5-5", gollmiver.ReasoningConfig{Effort: "none"}, true, false,
			func(b map[string]any) bool { return b["thinking"] == nil && b["output_config"] == nil }},
		{"xhigh refused on 4.6", "claude-sonnet-4-6", gollmiver.ReasoningConfig{Effort: "xhigh"}, false, true, nil},
		{"budget on 4.5", "claude-haiku-4-5", gollmiver.ReasoningConfig{BudgetTokens: new(2048)}, false, false,
			func(b map[string]any) bool { return b["thinking"].(map[string]any)["budget_tokens"] == 2048.0 }},
		{"effort on budget-only 4.5", "claude-haiku-4-5", gollmiver.ReasoningConfig{Effort: "high"}, false, true, nil},
		{"budget refused on adaptive-only", "claude-sonnet-5-5", gollmiver.ReasoningConfig{BudgetTokens: new(2048)}, false, true, nil},
		{"budget too large", "claude-sonnet-4-6", gollmiver.ReasoningConfig{BudgetTokens: new(8192)}, false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, url := serve(t, "recorded/complete.json")
			req := ask()
			req.MaxTokens = new(4096)
			req.Reasoning = &tc.r
			_, err := provider(t, url, func(c *gollmiver.Config) { c.Model = tc.model; c.Fallback = tc.fallback }).Complete(context.Background(), req)
			if tc.wantErr {
				if !errors.Is(err, gollmiver.ErrUnsupported) || s.n != 0 {
					t.Errorf("err = %v, sent %d", err, s.n)
				}
				return
			}
			if err != nil || !tc.check(s.body) {
				t.Errorf("err %v, body %v", err, s.body)
			}
		})
	}
}

func TestMidSystemOnOldModels(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Messages = append(req.Messages, gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{gollmiver.TextPart{Text: "ok"}}}, gollmiver.System("be brief"))
	old := func(c *gollmiver.Config) { c.Model = "claude-sonnet-4-6" }
	if _, err := provider(t, url, old).Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("fallback off: err = %v", err)
	}
	if _, err := provider(t, url, old, func(c *gollmiver.Config) { c.Fallback = true }).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.body["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["role"] != "user" {
		t.Errorf("mid system not converted: %v", last)
	}
}

func TestEmptyText(t *testing.T) {
	s, url := serve(t, "recorded/complete.json")
	req := ask()
	req.Messages = []gollmiver.Message{gollmiver.System(""), {Role: gollmiver.RoleUser, Parts: []gollmiver.Part{gollmiver.TextPart{}, gollmiver.TextPart{Text: "hi"}}}}
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s.body["system"] != nil || len(s.body["messages"].([]any)[0].(map[string]any)["content"].([]any)) != 1 {
		t.Errorf("body = %v", s.body)
	}
	req.Messages = []gollmiver.Message{{Role: gollmiver.RoleUser, Parts: []gollmiver.Part{gollmiver.TextPart{}}}}
	if _, err := provider(t, url).Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("empty message: err = %v", err)
	}
}

func TestStreamStall(t *testing.T) {
	url := conformance.StallServer(t, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-test\",\"usage\":{\"input_tokens\":5}}}\n\n"+
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hel\"}}\n\n")
	s := gollmiver.Wrap(provider(t, url), gollmiver.StreamIdleTimeout(100*time.Millisecond)).Stream(context.Background(), ask())
	_, err := gollmiver.Collect(s)
	var e *gollmiver.Error
	if !errors.As(err, &e) || !errors.Is(err, gollmiver.ErrStreamIdle) || e.Partial.Text() != "Hel" {
		t.Errorf("err = %v", err)
	}
}
