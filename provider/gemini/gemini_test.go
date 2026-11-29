package gemini_test

import (
	"context"
	"encoding/base64"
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
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/gemini"
)

// These fixtures follow the documented response format; they are not
// recorded. The suite below records them once a key is available.

type server struct {
	path   string
	header http.Header
	body   map[string]any
}

func serve(t *testing.T, fixture string, status int) (*server, string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.path = r.URL.RequestURI()
		s.header = r.Header.Clone()
		s.body = nil
		_ = json.NewDecoder(r.Body).Decode(&s.body)
		w.WriteHeader(status)
		_, _ = w.Write(data)
	}))
	t.Cleanup(ts.Close)
	return s, ts.URL
}

func provider(t *testing.T, url string) gollmiver.Provider {
	t.Helper()
	p, err := gemini.New(gollmiver.Config{BaseURL: url, Model: "gemini-test", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ask() gollmiver.Request {
	return gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}}
}

func TestUnsetFieldsAreNotSent(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	if _, err := provider(t, url).Complete(context.Background(), ask()); err != nil {
		t.Fatal(err)
	}
	if keys := slices.Sorted(maps.Keys(s.body)); !slices.Equal(keys, []string{"contents"}) {
		t.Errorf("body keys = %v", keys)
	}
	if s.path != "/v1beta/models/gemini-test:generateContent" || s.header.Get("x-goog-api-key") != "k" {
		t.Errorf("request %s %v", s.path, s.header)
	}
}

func TestEncode(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	req := gollmiver.Request{
		Messages: []gollmiver.Message{
			gollmiver.System("be brief"),
			gollmiver.User("read a.txt"),
			{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
				gollmiver.ReasoningPart{Driver: gemini.Name, Text: "need file", Signature: "s1"},
				gollmiver.ToolCall{ID: "gollmiver-abc", Name: "fs.read", Arguments: `{"path":"a.txt"}`, Signature: "s2"},
			}},
			gollmiver.ToolResult("gollmiver-abc", "contents of a"),
		},
		Tools:          []gollmiver.Tool{{Name: "fs.read", Parameters: map[string]any{"type": "object"}}},
		ToolChoice:     &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceTool, Name: "fs.read"},
		Temperature:    new(0.0),
		MaxTokens:      new(100),
		Seed:           new(int64(7)),
		ResponseFormat: &gollmiver.ResponseFormat{Schema: map[string]any{"type": "object"}},
		Reasoning:      &gollmiver.ReasoningConfig{Effort: "low"},
	}
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	b := s.body
	if _, ok := b["model"]; ok {
		t.Error("model belongs in the path, not the body")
	}
	if b["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"] != "be brief" {
		t.Errorf("systemInstruction = %v", b["systemInstruction"])
	}
	contents := b["contents"].([]any)
	model := contents[1].(map[string]any)
	parts := model["parts"].([]any)
	thought, call := parts[0].(map[string]any), parts[1].(map[string]any)
	if model["role"] != "model" || thought["thought"] != true || thought["thoughtSignature"] != "s1" {
		t.Errorf("thought part = %v", thought)
	}
	fc := call["functionCall"].(map[string]any)
	if fc["name"] != "fs_read" || fc["id"] != nil || call["thoughtSignature"] != "s2" {
		t.Errorf("call part = %v", call)
	}
	fr := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["name"] != "fs_read" || fr["id"] != nil || fr["response"].(map[string]any)["result"] != "contents of a" {
		t.Errorf("functionResponse = %v", fr)
	}
	gen := b["generationConfig"].(map[string]any)
	if gen["temperature"] != 0.0 || gen["maxOutputTokens"] != 100.0 || gen["seed"] != 7.0 ||
		gen["responseMimeType"] != "application/json" || gen["thinkingConfig"].(map[string]any)["thinkingLevel"] != "LOW" {
		t.Errorf("generationConfig = %v", gen)
	}
	fcc := b["toolConfig"].(map[string]any)["functionCallingConfig"].(map[string]any)
	if fcc["mode"] != "ANY" || fcc["allowedFunctionNames"].([]any)[0] != "fs_read" {
		t.Errorf("functionCallingConfig = %v", fcc)
	}
}

func TestDecode(t *testing.T) {
	_, url := serve(t, "complete.json", 200)
	r, err := provider(t, url).Complete(context.Background(), ask())
	if err != nil {
		t.Fatal(err)
	}
	want := []gollmiver.Part{
		gollmiver.ReasoningPart{Driver: gemini.Name, Text: "Thinking about greetings."},
		gollmiver.ReasoningPart{Driver: gemini.Name, Signature: "c2lnLXRleHQ="},
		gollmiver.TextPart{Text: "Hello there!"},
	}
	if !slices.Equal(r.Message.Parts, want) {
		t.Errorf("parts = %#v", r.Message.Parts)
	}
	u := r.Usage
	if r.FinishReason != gollmiver.FinishStop || r.Model != "gemini-test-001" || u.InputTokens != 12 ||
		u.OutputTokens != 24 || u.ReasoningTokens != 20 || u.CacheReadTokens != 8 {
		t.Errorf("finish %q model %q usage %+v", r.FinishReason, r.Model, u)
	}
}

// The signature on text must go back on that text.
func TestTextSignatureRoundTrip(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	p := provider(t, url)
	r, err := p.Complete(context.Background(), ask())
	if err != nil {
		t.Fatal(err)
	}
	req := ask()
	req.Messages = append(req.Messages, r.Message, gollmiver.User("again"))
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	parts := s.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)
	last := parts[len(parts)-1].(map[string]any)
	if last["text"] != "Hello there!" || last["thoughtSignature"] != "c2lnLXRleHQ=" {
		t.Errorf("parts = %v", parts)
	}
}

func TestToolCalls(t *testing.T) {
	_, url := serve(t, "tools.json", 200)
	req := ask()
	req.Tools = []gollmiver.Tool{{Name: "fs.read"}, {Name: "get_time"}}
	r, err := provider(t, url).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	calls := r.Message.ToolCalls()
	if r.FinishReason != gollmiver.FinishToolCalls || len(calls) != 2 {
		t.Fatalf("finish %q, calls %+v", r.FinishReason, calls)
	}
	if c := calls[0]; c.Name != "fs.read" || c.Arguments != `{"path": "a.txt"}` || c.Signature != "c2lnLWNhbGw=" || !strings.HasPrefix(c.ID, "gollmiver-") {
		t.Errorf("call 0 = %+v", c)
	}
	if calls[1].ID != "fc-2" || calls[1].Arguments != "{}" {
		t.Errorf("call 1 = %+v", calls[1])
	}
}

func TestHTTPError(t *testing.T) {
	_, url := serve(t, "error_404.json", 404)
	_, err := provider(t, url).Complete(context.Background(), ask())
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Code != "NOT_FOUND" || !strings.Contains(e.Message, "not found") || e.Class() != gollmiver.ClassInvalid {
		t.Errorf("err = %v", err)
	}
}

func TestStream(t *testing.T) {
	s, url := serve(t, "stream.sse", 200)
	var text string
	var deltas []gollmiver.ToolCallDelta
	var final *gollmiver.Response
	for c, err := range provider(t, url).Stream(context.Background(), ask()) {
		if err != nil {
			t.Fatal(err)
		}
		text += c.Text
		if c.ToolCall != nil {
			deltas = append(deltas, *c.ToolCall)
		}
		final = c.Response
	}
	if s.path != "/v1beta/models/gemini-test:streamGenerateContent?alt=sse" {
		t.Errorf("path = %s", s.path)
	}
	if text != "Hello." || len(deltas) != 1 || deltas[0].Name != "get_time" {
		t.Errorf("text %q, deltas %+v", text, deltas)
	}
	if final == nil || final.Text() != "Hello." || final.FinishReason != gollmiver.FinishToolCalls ||
		final.Message.ToolCalls()[0].Signature != "c2ln" || final.Usage.TotalTokens != 11 {
		t.Errorf("final = %+v", final)
	}
}

func TestStreamCutOff(t *testing.T) {
	_, url := serve(t, "stream_cut.sse", 200)
	if _, err := gollmiver.Collect(provider(t, url).Stream(context.Background(), ask())); !errors.Is(err, gollmiver.ErrIncompleteStream) {
		t.Errorf("err = %v", err)
	}
}

func TestToolResultWithoutCall(t *testing.T) {
	_, url := serve(t, "complete.json", 200)
	req := ask()
	req.Messages = append(req.Messages, gollmiver.ToolResult("missing", "x"))
	if _, err := provider(t, url).Complete(context.Background(), req); err == nil {
		t.Error("want an error for a tool result with no matching call")
	}
}

// Recording needs GEMINI_API_KEY (or GOOGLE_API_KEY); it skips without one.
var suite = conformance.Suite{
	Dir: "testdata/recorded",
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		p, err := gemini.New(gollmiver.Config{Model: "gemini-3-flash", APIKey: record.Key(t, "GEMINI_API_KEY", "GOOGLE_API_KEY"), HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		return p
	},
}

func TestRecord(t *testing.T) { suite.Record(t) }

func reasoningBody(t *testing.T, model string, r *gollmiver.ReasoningConfig) (map[string]any, error) {
	t.Helper()
	s, url := serve(t, "complete.json", 200)
	p, err := gemini.New(gollmiver.Config{BaseURL: url, Model: model})
	if err != nil {
		t.Fatal(err)
	}
	req := ask()
	req.Reasoning = r
	_, err = p.Complete(context.Background(), req)
	if s.body == nil {
		return nil, err
	}
	return s.body["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any), err
}

func TestReasoningStyles(t *testing.T) {
	if _, err := reasoningBody(t, "gemini-3.6-flash", &gollmiver.ReasoningConfig{Effort: "low", BudgetTokens: new(100)}); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("effort and budget together: err = %v", err)
	}
	if _, err := reasoningBody(t, "gemini-3.6-flash", &gollmiver.ReasoningConfig{Effort: "none"}); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("none on a level model: err = %v", err)
	}
	if tc, err := reasoningBody(t, "gemini-2.5-flash", &gollmiver.ReasoningConfig{Effort: "none"}); err != nil || tc["thinkingBudget"] != 0.0 {
		t.Errorf("none on 2.5: %v %v", tc, err)
	}
	if _, err := reasoningBody(t, "gemini-2.5-pro", &gollmiver.ReasoningConfig{Effort: "high"}); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("effort level on a budget model: err = %v", err)
	}
	if tc, err := reasoningBody(t, "gemini-2.5-pro", &gollmiver.ReasoningConfig{BudgetTokens: new(2048)}); err != nil || tc["thinkingBudget"] != 2048.0 {
		t.Errorf("budget on 2.5: %v %v", tc, err)
	}
}

func TestUnsignedCallGetsPlaceholder(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	req := ask()
	req.Messages = append(req.Messages,
		gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
			gollmiver.ToolCall{ID: "call_1", Name: "a"},
			gollmiver.ToolCall{ID: "call_2", Name: "b"},
		}},
		gollmiver.ToolResult("call_1", "x"), gollmiver.ToolResult("call_2", "y"))
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	parts := s.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)
	if parts[0].(map[string]any)["thoughtSignature"] != base64.StdEncoding.EncodeToString([]byte("skip_thought_signature_validator")) || parts[1].(map[string]any)["thoughtSignature"] != nil {
		t.Errorf("parts = %v", parts)
	}
	results := s.body["contents"].([]any)[2].(map[string]any)["parts"].([]any)
	if len(results) != 2 {
		t.Errorf("tool results should share one user turn: %v", results)
	}
}

func TestSignatureBeforeCallKeepsOrder(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	req := ask()
	req.Messages = append(req.Messages, gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
		gollmiver.ReasoningPart{Driver: gemini.Name, Signature: "sig-first"},
		gollmiver.ToolCall{ID: "call_1", Name: "a", Signature: "sig-call"},
	}}, gollmiver.ToolResult("call_1", "x"))
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	parts := s.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)
	if len(parts) != 2 || parts[0].(map[string]any)["thoughtSignature"] != "sig-first" || parts[1].(map[string]any)["functionCall"] == nil {
		t.Errorf("parts = %v", parts)
	}
}

func TestGemini3CallIDs(t *testing.T) {
	s, url := serve(t, "tools_ids.json", 200)
	p := provider(t, url)
	req := ask()
	req.Tools = []gollmiver.Tool{{Name: "get_weather"}}
	r, err := p.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	calls := r.Message.ToolCalls()
	if calls[0].ID != "abc1" || calls[1].ID != "abc2" {
		t.Fatalf("calls = %+v", calls)
	}
	req.Messages = append(req.Messages, r.Message, gollmiver.ToolResult("abc1", `{"temp": 18}`), gollmiver.ToolResult("abc2", `{"temp": 24}`))
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	results := s.body["contents"].([]any)[2].(map[string]any)["parts"].([]any)
	fr := results[1].(map[string]any)["functionResponse"].(map[string]any)
	if fr["id"] != "abc2" || fr["name"] != "get_weather" || fr["response"].(map[string]any)["temp"] != 24.0 {
		t.Errorf("functionResponse = %v", fr)
	}
}

func TestStreamTrailingSignature(t *testing.T) {
	_, streamURL := serve(t, "stream_signed.sse", 200)
	r, err := gollmiver.Collect(provider(t, streamURL).Stream(context.Background(), ask()))
	if err != nil {
		t.Fatal(err)
	}
	if r.Text() != "Paris is the capital." {
		t.Errorf("text = %q", r.Text())
	}
	req := ask()
	req.Messages = append(req.Messages, r.Message, gollmiver.User("thanks"))
	s, url := serve(t, "complete.json", 200)
	if _, err := provider(t, url).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	parts := s.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)
	last := parts[len(parts)-1].(map[string]any)
	if last["thoughtSignature"] != "dHJhaWxpbmc=" {
		t.Errorf("trailing signature lost: %v", parts)
	}
}

func TestGemini25NoIDsOrPlaceholder(t *testing.T) {
	s, url := serve(t, "complete.json", 200)
	p, err := gemini.New(gollmiver.Config{BaseURL: url, Model: "gemini-2.5-flash"})
	if err != nil {
		t.Fatal(err)
	}
	req := ask()
	req.Messages = append(req.Messages,
		gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{gollmiver.ToolCall{ID: "abc", Name: "a"}}},
		gollmiver.ToolResult("abc", "x"))
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	call := s.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)[0].(map[string]any)
	fr := s.body["contents"].([]any)[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if call["functionCall"].(map[string]any)["id"] != nil || call["thoughtSignature"] != nil || fr["id"] != nil {
		t.Errorf("2.5 got ids or a placeholder: %v / %v", call, fr)
	}
}

func TestSignatureRetry(t *testing.T) {
	var bodies []map[string]any
	replies := []string{"error_signature.json", "complete.json"}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		f := replies[min(len(bodies)-1, 1)]
		data, _ := os.ReadFile("testdata/" + f)
		if f == "error_signature.json" {
			w.WriteHeader(400)
		}
		_, _ = w.Write(data)
	}))
	defer ts.Close()
	p, _ := gemini.New(gollmiver.Config{BaseURL: ts.URL, Model: "gemini-3.6-flash", Fallback: true, Logger: slog.New(slog.DiscardHandler)})
	req := ask()
	req.Messages = append(req.Messages,
		gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{gollmiver.ToolCall{ID: "abc", Name: "a", Signature: "foreign"}}},
		gollmiver.ToolResult("abc", "x"))
	r, err := p.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	call := bodies[1]["contents"].([]any)[1].(map[string]any)["parts"].([]any)[0].(map[string]any)
	if len(bodies) != 2 || call["thoughtSignature"] != base64.StdEncoding.EncodeToString([]byte("skip_thought_signature_validator")) {
		t.Errorf("retry part = %v", call)
	}
	if len(r.Wire.Adjustments) != 1 || r.Wire.Adjustments[0].Quirk != "gemini-signature-retry" {
		t.Errorf("adjustments = %+v", r.Wire.Adjustments)
	}
}

func TestGeminiMatrix(t *testing.T) {
	if _, err := reasoningBody(t, "gemini-3.7-flash", &gollmiver.ReasoningConfig{Effort: "minimal"}); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("minimal on 3.7-flash: err = %v", err)
	}
	if s, _ := gollmiver.Spec(gemini.Name, "gemini-4-neon"); s.MaxOutputTokens != 1048576 || !slices.Contains(s.ReasoningEfforts, "xhigh") {
		t.Errorf("gemini-4-neon spec = %+v", s)
	}
}

func TestEmbed(t *testing.T) {
	s, url := serve(t, "embed.json", 200)
	e, err := gollmiver.NewEmbedder(gollmiver.Config{Driver: gemini.Name, BaseURL: url, Model: "gemini-embedding-001", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.Embed(context.Background(), gollmiver.EmbedRequest{Inputs: []string{"a", "b"}, Dimensions: new(3)})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Vectors) != 2 || r.Vectors[1][2] != -0.6 {
		t.Errorf("vectors = %v", r.Vectors)
	}
	reqs := s.body["requests"].([]any)
	first := reqs[0].(map[string]any)
	if s.path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" || first["model"] != "models/gemini-embedding-001" || first["outputDimensionality"] != 3.0 {
		t.Errorf("path %s, request %v", s.path, first)
	}
}

func TestStreamStall(t *testing.T) {
	url := conformance.StallServer(t, "data: {\"candidates\": [{\"content\": {\"role\": \"model\", \"parts\": [{\"text\": \"Hel\"}]}}]}\n\n")
	s := gollmiver.Wrap(provider(t, url), gollmiver.StreamIdleTimeout(100*time.Millisecond)).Stream(context.Background(), ask())
	_, err := gollmiver.Collect(s)
	var e *gollmiver.Error
	if !errors.As(err, &e) || !errors.Is(err, gollmiver.ErrStreamIdle) || e.Partial.Text() != "Hel" {
		t.Errorf("err = %v", err)
	}
}
