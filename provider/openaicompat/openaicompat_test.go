package openaicompat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// server records each request body and answers with the next reply.
type server struct {
	t       *testing.T
	mu      sync.Mutex
	bodies  []map[string]any
	headers []http.Header
	replies []reply
}

type reply struct {
	status  int
	fixture string
	header  map[string]string
}

func newServer(t *testing.T, replies ...reply) (*server, *httptest.Server) {
	s := &server{t: t, replies: replies}
	ts := httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(ts.Close)
	return s, ts
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/chat/completions" {
		s.t.Errorf("path = %s", r.URL.Path)
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.t.Errorf("decode request: %v", err)
	}
	s.mu.Lock()
	s.bodies = append(s.bodies, body)
	s.headers = append(s.headers, r.Header.Clone())
	rep := s.replies[0]
	if len(s.replies) > 1 {
		s.replies = s.replies[1:]
	}
	s.mu.Unlock()

	data, err := os.ReadFile("testdata/" + rep.fixture)
	if err != nil {
		s.t.Fatal(err)
	}
	for k, v := range rep.header {
		w.Header().Set(k, v)
	}
	if strings.HasSuffix(rep.fixture, ".sse") {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	w.WriteHeader(cmpOr(rep.status, 200))
	_, _ = w.Write(data)
}

func (s *server) body(i int) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[i]
}

func cmpOr(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func newProvider(t *testing.T, ts *httptest.Server, mod ...func(*gollmiver.Config)) gollmiver.Provider {
	t.Helper()
	cfg := gollmiver.Config{Driver: openaicompat.Name, BaseURL: ts.URL + "/v1/", Model: "test-model", APIKey: "sk-test"}
	for _, m := range mod {
		m(&cfg)
	}
	p, err := gollmiver.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func hello() gollmiver.Request {
	return gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}}
}

func TestUnsetFieldsAreNotSent(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"})
	if _, err := newProvider(t, ts).Complete(context.Background(), hello()); err != nil {
		t.Fatal(err)
	}
	keys := slices.Sorted(maps.Keys(s.body(0)))
	if !slices.Equal(keys, []string{"messages", "model"}) {
		t.Errorf("body keys = %v, want only messages and model", keys)
	}
}

func TestSetFieldsAreSent(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"})
	req := hello()
	req.Model = "other-model"
	req.Temperature = new(0.0) // zero is a value, not unset
	req.TopP = new(0.9)
	req.MaxTokens = new(100)
	req.Seed = new(int64(42))
	req.Stop = []string{"END"}
	req.Tools = []gollmiver.Tool{{Name: "f"}}
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceTool, Name: "f"}
	req.ResponseFormat = &gollmiver.ResponseFormat{Schema: map[string]any{"type": "object"}, Strict: true}
	req.Reasoning = &gollmiver.ReasoningConfig{Effort: "low"}
	req.Extra = map[string]any{"top_p": 0.5, "user": "u1"}
	r, err := newProvider(t, ts).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	b := s.body(0)
	want := map[string]any{
		"model": "other-model", "temperature": 0.0, "top_p": 0.5, "max_tokens": 100.0,
		"seed": 42.0, "reasoning_effort": "low", "user": "u1",
	}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s = %v, want %v", k, b[k], v)
		}
	}
	rf := b["response_format"].(map[string]any)
	js := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["name"] != "response" || js["strict"] != true {
		t.Errorf("response_format = %v", rf)
	}
	if tc := b["tool_choice"].(map[string]any); tc["function"].(map[string]any)["name"] != "f" {
		t.Errorf("tool_choice = %v", tc)
	}
	if r.Wire.Sent["top_p"] != 0.5 || r.Wire.Sent["messages"] != nil {
		t.Errorf("Wire.Sent = %v", r.Wire.Sent)
	}
}

func TestBudgetTokensUnsupported(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "complete.json"})
	req := hello()
	req.Reasoning = &gollmiver.ReasoningConfig{BudgetTokens: new(1000)}
	_, err := newProvider(t, ts).Complete(context.Background(), req)
	if !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

func TestMissingModel(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "complete.json"})
	p := newProvider(t, ts, func(c *gollmiver.Config) { c.Model = "" })
	_, err := p.Complete(context.Background(), hello())
	if !errors.Is(err, gollmiver.ErrMissingParam) {
		t.Errorf("err = %v, want ErrMissingParam", err)
	}
}

func TestBaseURLRequired(t *testing.T) {
	if _, err := gollmiver.New(gollmiver.Config{Driver: openaicompat.Name}); err == nil {
		t.Error("want error without BaseURL")
	}
}

func TestAuthHeader(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"}, reply{fixture: "complete.json"})
	_, _ = newProvider(t, ts).Complete(context.Background(), hello())
	_, _ = newProvider(t, ts, func(c *gollmiver.Config) { c.APIKey = "" }).Complete(context.Background(), hello())
	if got := s.headers[0].Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("Authorization = %q", got)
	}
	if got := s.headers[1].Get("Authorization"); got != "" {
		t.Errorf("no key: Authorization = %q, want none", got)
	}
}

func TestEncodeMessages(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"})
	req := gollmiver.Request{Messages: []gollmiver.Message{
		gollmiver.System("be brief"),
		{Role: gollmiver.RoleUser, Parts: []gollmiver.Part{
			gollmiver.TextPart{Text: "what is this?"},
			gollmiver.ImagePart{MediaType: "image/png", Data: []byte{1, 2, 3}},
		}},
		{
			Role: gollmiver.RoleAssistant,
			Parts: []gollmiver.Part{
				gollmiver.ReasoningPart{Driver: openaicompat.Name, Text: "hmm"},
				gollmiver.ToolCall{ID: "call_1", Name: "look", Arguments: `{"x":1}`},
			},
		},
		gollmiver.ToolResult("call_1", "a cat"),
	}}
	if _, err := newProvider(t, ts).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.body(0)["messages"].([]any)
	if m := msgs[0].(map[string]any); m["content"] != "be brief" {
		t.Errorf("text-only content should be a string: %v", m)
	}
	parts := msgs[1].(map[string]any)["content"].([]any)
	if url := parts[1].(map[string]any)["image_url"].(map[string]any)["url"]; url != "data:image/png;base64,AQID" {
		t.Errorf("image url = %v", url)
	}
	a := msgs[2].(map[string]any)
	if _, ok := a["reasoning_content"]; ok {
		t.Error("plain dialect must not send reasoning back")
	}
	if a["content"] != nil {
		t.Errorf("tool-call-only message should omit content: %v", a)
	}
	call := a["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if call["arguments"] != `{"x":1}` {
		t.Errorf("arguments = %v", call["arguments"])
	}
	if m := msgs[3].(map[string]any); m["role"] != "tool" || m["tool_call_id"] != "call_1" || m["content"] != "a cat" {
		t.Errorf("tool result = %v", m)
	}
}

func TestSendReasoningDialect(t *testing.T) {
	gollmiver.Register("compat-reasoning-test", func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return openaicompat.NewDialect(cfg, openaicompat.Dialect{Driver: "compat-reasoning-test", SendReasoning: true})
	})
	s, ts := newServer(t, reply{fixture: "complete.json"})
	p := newProvider(t, ts, func(c *gollmiver.Config) { c.Driver = "compat-reasoning-test" })
	req := gollmiver.Request{Messages: []gollmiver.Message{{
		Role: gollmiver.RoleAssistant,
		Parts: []gollmiver.Part{
			gollmiver.ReasoningPart{Driver: "compat-reasoning-test", Text: "mine"},
			gollmiver.ReasoningPart{Driver: "someone-else", Text: "theirs"},
			gollmiver.TextPart{Text: "ok"},
		},
	}}}
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	m := s.body(0)["messages"].([]any)[0].(map[string]any)
	if m["reasoning_content"] != "mine" {
		t.Errorf("reasoning_content = %v, want only this driver's reasoning", m["reasoning_content"])
	}
}

func TestDecodeComplete(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "complete.json"})
	r, err := newProvider(t, ts).Complete(context.Background(), hello())
	if err != nil {
		t.Fatal(err)
	}
	if r.Text() != "Hello there." || r.Model != "test-model-2025" || r.FinishReason != gollmiver.FinishStop {
		t.Errorf("got %q %q %q", r.Text(), r.Model, r.FinishReason)
	}
	rp, ok := r.Message.Parts[0].(gollmiver.ReasoningPart)
	if !ok || rp.Text != "User greeted me." || rp.Driver != openaicompat.Name {
		t.Errorf("reasoning part = %+v", r.Message.Parts[0])
	}
	want := gollmiver.Usage{InputTokens: 12, OutputTokens: 5, TotalTokens: 17, CacheReadTokens: 8, ReasoningTokens: 3}
	if r.Usage != want {
		t.Errorf("usage = %+v", r.Usage)
	}
	if len(r.Wire.Attempts) != 1 || r.Wire.Attempts[0].StatusCode != 200 {
		t.Errorf("attempts = %+v", r.Wire.Attempts)
	}
}

func TestDecodeToolCallsKeepsRawArguments(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "tools.json"})
	r, err := newProvider(t, ts).Complete(context.Background(), hello())
	if err != nil {
		t.Fatal(err)
	}
	if r.FinishReason != gollmiver.FinishToolCalls || len(r.Message.ToolCalls()) != 1 {
		t.Fatalf("got %+v", r)
	}
	// The fixture's arguments are deliberately malformed JSON.
	if c := r.Message.ToolCalls()[0]; c.ID != "call_1" || c.Name != "get_weather" || c.Arguments != `{"city": "Paris"` {
		t.Errorf("tool call = %+v", c)
	}
	if len(r.Message.Parts) != 1 {
		t.Errorf("null content should give only the tool call part: %+v", r.Message.Parts)
	}
}

func TestHTTPError(t *testing.T) {
	_, ts := newServer(t, reply{status: 429, fixture: "error_429.json", header: map[string]string{"Retry-After": "7"}})
	_, err := newProvider(t, ts).Complete(context.Background(), hello())
	var e *gollmiver.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *gollmiver.Error", err)
	}
	if e.StatusCode != 429 || e.Code != "rate_limit_exceeded" || e.Message != "Rate limit reached" || e.RetryAfter != 7*time.Second {
		t.Errorf("error = %+v", e)
	}
	if !strings.Contains(e.Body, "rate_limit_exceeded") {
		t.Errorf("Body = %q", e.Body)
	}
	if len(e.Wire.Attempts) != 1 || e.Wire.Attempts[0].RetryAfter != 7*time.Second || e.Wire.Sent["model"] != "test-model" {
		t.Errorf("wire = %+v", e.Wire)
	}
}

func TestQuirksFromUserMatrix(t *testing.T) {
	m, err := gollmiver.ParseMatrix([]byte(`[openai-compatible."test-*"]` + "\nquirks = [\"no-seed\"]"))
	if err != nil {
		t.Fatal(err)
	}
	s, ts := newServer(t, reply{fixture: "complete.json"})
	req := hello()
	req.Seed = new(int64(1))

	// Fallback off: refused before anything is sent.
	_, err = newProvider(t, ts, func(c *gollmiver.Config) { c.Matrix = m }).Complete(context.Background(), req)
	if !errors.Is(err, gollmiver.ErrUnsupported) || len(s.bodies) != 0 {
		t.Fatalf("fallback off: err = %v, sent %d requests; want ErrUnsupported and none", err, len(s.bodies))
	}

	// Fallback on: seed is dropped and recorded.
	r, err := newProvider(t, ts, func(c *gollmiver.Config) {
		c.Matrix = m
		c.Fallback = true
		c.Logger = slog.New(slog.DiscardHandler)
	}).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.body(0)["seed"]; ok {
		t.Error("seed was sent despite the no-seed quirk")
	}
	if len(r.Wire.Adjustments) != 1 || r.Wire.Adjustments[0].Quirk != "no-seed" {
		t.Errorf("adjustments = %+v", r.Wire.Adjustments)
	}
}

func init() {
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name: "test-drop-temperature-on-400",
		Recover: func(req *gollmiver.Request, _ gollmiver.ModelSpec, rejected *gollmiver.Error) []gollmiver.Adjustment {
			if rejected.StatusCode != 400 || req.Temperature == nil {
				return nil
			}
			from := *req.Temperature
			req.Temperature = nil
			return []gollmiver.Adjustment{{Param: "temperature", From: from, Reason: "rejected"}}
		},
	})
}

func TestFallbackRecovers(t *testing.T) {
	m, _ := gollmiver.ParseMatrix([]byte(`[openai-compatible."*"]` + "\nquirks = [\"test-drop-temperature-on-400\"]"))
	req := hello()
	req.Temperature = new(1.5)

	// Off: the rejection is returned as is.
	_, ts := newServer(t, reply{status: 400, fixture: "error_429.json"}, reply{fixture: "complete.json"})
	_, err := newProvider(t, ts, func(c *gollmiver.Config) { c.Matrix = m }).Complete(context.Background(), req)
	if err == nil {
		t.Fatal("fallback off: want the 400")
	}

	// On: the quirk drops temperature and the request is sent again.
	s, ts := newServer(t, reply{status: 400, fixture: "error_429.json"}, reply{fixture: "complete.json"})
	p := newProvider(t, ts, func(c *gollmiver.Config) {
		c.Matrix = m
		c.Fallback = true
		c.Logger = nil
	})
	r, err := p.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.body(1)["temperature"]; ok {
		t.Error("retry still sent temperature")
	}
	if len(r.Wire.Attempts) != 2 || r.Wire.Attempts[0].StatusCode != 400 || len(r.Wire.Adjustments) != 1 {
		t.Errorf("wire = %+v", r.Wire)
	}
}

func TestErrorInOKReply(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "error_429.json"}) // a 200 whose body is an error
	_, err := newProvider(t, ts).Complete(context.Background(), hello())
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Message != "Rate limit reached" || e.Code != "rate_limit_exceeded" {
		t.Errorf("err = %v", err)
	}
}

func TestFallbackWarnsWithDirectConstructor(t *testing.T) {
	m, _ := gollmiver.ParseMatrix([]byte(`[openai-compatible."*"]` + "\nquirks = [\"test-drop-temperature-on-400\"]"))
	_, ts := newServer(t, reply{status: 400, fixture: "error_429.json"}, reply{fixture: "complete.json"})
	var buf bytes.Buffer
	p, err := openaicompat.New(gollmiver.Config{
		BaseURL: ts.URL + "/v1", Model: "test-model", Matrix: m, Fallback: true,
		Logger: slog.New(slog.NewTextHandler(&buf, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := hello()
	req.Temperature = new(1.5)
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "test-drop-temperature-on-400") {
		t.Errorf("no warning logged: %q", buf.String())
	}
}

func collectStream(t *testing.T, s gollmiver.Stream) (text, reasoning string, deltas []*gollmiver.ToolCallDelta, final *gollmiver.Response, err error) {
	t.Helper()
	for c, e := range s {
		if e != nil {
			return text, reasoning, deltas, nil, e
		}
		text += c.Text
		reasoning += c.Reasoning
		if c.ToolCall != nil {
			deltas = append(deltas, c.ToolCall)
		}
		if c.Response != nil {
			final = c.Response
		}
	}
	return
}

func TestStream(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "stream.sse"})
	text, reasoning, _, r, err := collectStream(t, newProvider(t, ts).Stream(context.Background(), hello()))
	if err != nil {
		t.Fatal(err)
	}
	if text != "Hello." || reasoning != "Think" {
		t.Errorf("streamed %q / %q", text, reasoning)
	}
	if r == nil || r.Text() != "Hello." || r.FinishReason != gollmiver.FinishStop || r.Usage.TotalTokens != 6 {
		t.Errorf("final = %+v", r)
	}
	b := s.body(0)
	if b["stream"] != true || b["stream_options"].(map[string]any)["include_usage"] != true {
		t.Errorf("stream body = %v", b)
	}
}

func TestStreamToolCalls(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "stream_tools.sse"})
	_, _, deltas, r, err := collectStream(t, newProvider(t, ts).Stream(context.Background(), hello()))
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas) != 4 {
		t.Errorf("got %d tool call deltas, want 4", len(deltas))
	}
	want := []gollmiver.ToolCall{
		{ID: "call_1", Name: "get_weather", Arguments: `{"city":"Paris"}`},
		{ID: "call_2", Name: "get_time", Arguments: `{}`},
	}
	if r == nil || !slices.Equal(r.Message.ToolCalls(), want) || r.FinishReason != gollmiver.FinishToolCalls {
		t.Errorf("final = %+v", r)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "stream_error.sse"})
	text, _, _, _, err := collectStream(t, newProvider(t, ts).Stream(context.Background(), hello()))
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Message != "upstream overloaded" || e.Code != "503" {
		t.Errorf("err = %v", err)
	}
	if text != "Hi" {
		t.Errorf("text before the error = %q", text)
	}
}

func TestStreamCutOff(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "stream_cut.sse"})
	_, _, _, _, err := collectStream(t, newProvider(t, ts).Stream(context.Background(), hello()))
	if !errors.Is(err, gollmiver.ErrIncompleteStream) {
		t.Errorf("err = %v, want ErrIncompleteStream", err)
	}
}

func TestStreamHTTPErrorFirst(t *testing.T) {
	_, ts := newServer(t, reply{status: 429, fixture: "error_429.json"})
	n := 0
	for c, err := range newProvider(t, ts).Stream(context.Background(), hello()) {
		n++
		if err == nil || c != (gollmiver.Chunk{}) {
			t.Errorf("got (%v, %v), want a zero chunk and an error", c, err)
		}
	}
	if n != 1 {
		t.Errorf("yielded %d times, want 1", n)
	}
}

// closeTracker records whether the response body was closed.
type closeTracker struct {
	mu     sync.Mutex
	closed bool
}

func (c *closeTracker) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &trackedBody{ReadCloser: resp.Body, c: c}
	return resp, nil
}

type trackedBody struct {
	io.ReadCloser
	c *closeTracker
}

func (b *trackedBody) Close() error {
	b.c.mu.Lock()
	b.c.closed = true
	b.c.mu.Unlock()
	return b.ReadCloser.Close()
}

func TestStreamEarlyBreakClosesBody(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "stream.sse"})
	ct := &closeTracker{}
	p := newProvider(t, ts, func(c *gollmiver.Config) { c.HTTPClient = &http.Client{Transport: ct} })
	for _, err := range p.Stream(context.Background(), hello()) {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if !ct.closed {
		t.Error("breaking early did not close the response body")
	}
}

func TestCapabilitiesFromDefaults(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "complete.json"})
	if !newProvider(t, ts).Capabilities().Streaming {
		t.Error("defaults should mark streaming")
	}
}

func TestDottedToolNames(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "tools_dotted.json"})
	req := hello()
	req.Tools = []gollmiver.Tool{{Name: "fs.read"}}
	r, err := newProvider(t, ts).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	sent := s.body(0)["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)["name"]
	if sent != "fs_read" || r.Message.ToolCalls()[0].Name != "fs.read" {
		t.Errorf("sent %v, got back %q", sent, r.Message.ToolCalls()[0].Name)
	}
}

func TestImageDetail(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"})
	req := gollmiver.Request{Messages: []gollmiver.Message{{Role: gollmiver.RoleUser, Parts: []gollmiver.Part{
		gollmiver.ImagePart{URL: "https://x/y.png", Detail: "high"},
	}}}}
	if _, err := newProvider(t, ts).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	img := s.body(0)["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["image_url"].(map[string]any)
	if img["detail"] != "high" {
		t.Errorf("image_url = %v", img)
	}
}

func TestDropRejectedParam(t *testing.T) {
	s, ts := newServer(t, reply{status: 400, fixture: "error_temperature.json"}, reply{fixture: "complete.json"})
	req := hello()
	req.Temperature = new(0.5)
	r, err := newProvider(t, ts, func(c *gollmiver.Config) {
		c.Fallback = true
		c.Logger = slog.New(slog.DiscardHandler)
	}).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, sent := s.body(1)["temperature"]; sent || r.Wire.Adjustments[0].Quirk != "drop-rejected-param" {
		t.Errorf("retry body %v, adjustments %+v", s.body(1), r.Wire.Adjustments)
	}
}

func TestToolChoiceWithoutToolsDropped(t *testing.T) {
	s, ts := newServer(t, reply{fixture: "complete.json"})
	req := hello()
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceAuto}
	if _, err := newProvider(t, ts).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, sent := s.body(0)["tool_choice"]; sent {
		t.Error("tool_choice sent without tools")
	}
}

func TestErrorInsideChoices(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "choice_error.json"})
	_, err := newProvider(t, ts).Complete(context.Background(), hello())
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Message != "Upstream provider failed" || e.Class() != gollmiver.ClassUnknown && e.Code != "502" {
		t.Errorf("err = %v (code %q)", err, e.Code)
	}
}

func TestToolCallsWithStopFinish(t *testing.T) {
	_, ts := newServer(t, reply{fixture: "tools_stop.json"})
	r, err := newProvider(t, ts).Complete(context.Background(), hello())
	if err != nil || r.FinishReason != gollmiver.FinishToolCalls || r.RawFinishReason != "stop" {
		t.Errorf("finish %q raw %q err %v", r.FinishReason, r.RawFinishReason, err)
	}
}

func TestThinkTags(t *testing.T) {
	gollmiver.Register("compat-think-test", func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return openaicompat.NewDialect(cfg, openaicompat.Dialect{Driver: "compat-think-test", ThinkTags: true})
	})
	_, ts := newServer(t, reply{fixture: "think_tags.json"})
	r, err := newProvider(t, ts, func(c *gollmiver.Config) { c.Driver = "compat-think-test" }).Complete(context.Background(), hello())
	if err != nil {
		t.Fatal(err)
	}
	rp, _ := r.Message.Parts[0].(gollmiver.ReasoningPart)
	if r.Text() != "Hello!" || rp.Text != "User says hi." {
		t.Errorf("text %q, reasoning %+v", r.Text(), r.Message.Parts)
	}
}

func TestStreamStall(t *testing.T) {
	url := conformance.StallServer(t, "data: {\"id\":\"c\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"},\"finish_reason\":null}]}\n\n")
	p, err := openaicompat.New(gollmiver.Config{BaseURL: url, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := gollmiver.Wrap(p, gollmiver.StreamIdleTimeout(100*time.Millisecond)).Stream(context.Background(), hello())
	_, err = gollmiver.Collect(s)
	var e *gollmiver.Error
	if !errors.As(err, &e) || !errors.Is(err, gollmiver.ErrStreamIdle) || e.Partial.Text() != "Hel" || len(e.Wire.Attempts) != 1 {
		t.Errorf("err = %v, partial %+v", err, e)
	}
}
