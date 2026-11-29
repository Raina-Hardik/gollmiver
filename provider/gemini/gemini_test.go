package gemini_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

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
