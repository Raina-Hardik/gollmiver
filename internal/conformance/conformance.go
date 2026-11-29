// Package conformance is the scenario suite every driver runs: once live to
// record fixtures (`mise run record`), and on every test run against those
// fixtures, with no network.
package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
)

// Scenario is one request and the checks its reply must pass.
type Scenario struct {
	Name   string
	Stream bool
	Req    func() gollmiver.Request
	Check  func(t *testing.T, r *gollmiver.Response, err error)

	// Steps, if set, replaces Req for scenarios that need several calls.
	Steps func(p gollmiver.Provider) (*gollmiver.Response, error)
}

// Scenarios is the suite.
var Scenarios = []Scenario{
	{Name: "complete", Req: func() gollmiver.Request { return ask("Reply with one short friendly sentence.") }, Check: wantText},
	{Name: "stream", Stream: true, Req: func() gollmiver.Request { return ask("Reply with one short friendly sentence.") }, Check: wantText},
	{Name: "tools", Req: askWeather, Check: wantWeatherCall},
	{Name: "stream_tools", Stream: true, Req: askWeather, Check: wantWeatherCall},
	{
		Name: "json",
		Req: func() gollmiver.Request {
			r := ask(`Return a JSON object with the key "ok" set to true.`)
			r.ResponseFormat = &gollmiver.ResponseFormat{Schema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"ok": map[string]any{"type": "boolean"}},
				"required":             []string{"ok"},
				"additionalProperties": false,
			}, Strict: true}
			return r
		},
		Check: func(t *testing.T, r *gollmiver.Response, err error) {
			wantText(t, r, err)
			if r != nil && !json.Valid([]byte(r.Text())) {
				t.Errorf("not JSON: %q", r.Text())
			}
		},
	},
	{
		// The reply, reasoning and tool call included, goes back unchanged
		// with a tool result. Providers that check history reject edits.
		Name:  "tool_roundtrip",
		Steps: toolRoundTrip,
		Check: wantText,
	},
	{
		Name: "error_model",
		Req: func() gollmiver.Request {
			r := ask("hi")
			r.Model = "no-such-model"
			return r
		},
		Check: func(t *testing.T, r *gollmiver.Response, err error) {
			var e *gollmiver.Error
			if !errors.As(err, &e) || e.StatusCode < 400 || e.Message == "" || e.Body == "" {
				t.Errorf("err = %v", err)
			}
		},
	},
}

// WeatherTool is the tool the tool scenarios offer.
var WeatherTool = gollmiver.Tool{
	Name:        "get_weather",
	Description: "Get the current weather for a city.",
	Parameters: map[string]any{
		"type":       "object",
		"properties": map[string]any{"city": map[string]any{"type": "string"}},
		"required":   []string{"city"},
	},
}

func ask(text string) gollmiver.Request {
	return gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User(text)}, MaxTokens: new(1024)}
}

// AskWeather is the request the tool scenarios send.
func AskWeather() gollmiver.Request { return askWeather() }

func askWeather() gollmiver.Request {
	r := ask("What's the weather in Paris right now? Use the tool.")
	r.Tools = []gollmiver.Tool{WeatherTool}
	return r
}

// WantText checks for a plain text reply.
func WantText(t *testing.T, r *gollmiver.Response, err error) { t.Helper(); wantText(t, r, err) }

func wantText(t *testing.T, r *gollmiver.Response, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if r.Text() == "" || r.FinishReason != gollmiver.FinishStop || r.Usage.InputTokens == 0 || r.Model == "" {
		t.Errorf("response = %+v", r)
	}
}

func wantWeatherCall(t *testing.T, r *gollmiver.Response, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if r.FinishReason != gollmiver.FinishToolCalls || len(r.Message.ToolCalls()) == 0 {
		t.Fatalf("response = %+v", r)
	}
	c := r.Message.ToolCalls()[0]
	if c.ID == "" || c.Name != "get_weather" || !json.Valid([]byte(c.Arguments)) {
		t.Errorf("tool call = %+v", c)
	}
}

func toolRoundTrip(p gollmiver.Provider) (*gollmiver.Response, error) {
	return ToolRoundTrip(p, askWeather(), false, nil)
}

// ToolRoundTrip asks for a tool call (streamed if stream is set), sends the
// reply back unchanged with a result, and returns the final reply.
// firstCheck, if set, inspects the first reply.
func ToolRoundTrip(p gollmiver.Provider, req gollmiver.Request, stream bool, firstCheck func(*gollmiver.Response) error) (*gollmiver.Response, error) {
	var first *gollmiver.Response
	var err error
	if stream {
		first, err = gollmiver.Collect(p.Stream(context.Background(), req))
	} else {
		first, err = p.Complete(context.Background(), req)
	}
	if err != nil {
		return nil, err
	}
	calls := first.Message.ToolCalls()
	if len(calls) == 0 {
		return nil, errors.New("first reply made no tool call")
	}
	if firstCheck != nil {
		if err := firstCheck(first); err != nil {
			return nil, err
		}
	}
	req.Messages = append(req.Messages, first.Message)
	for _, c := range calls {
		req.Messages = append(req.Messages, gollmiver.ToolResult(c.ID, `{"temp_c": 18, "sky": "clear"}`))
	}
	return p.Complete(context.Background(), req)
}

// Run sends the scenario's request.
func Run(p gollmiver.Provider, sc Scenario) (*gollmiver.Response, error) {
	if sc.Steps != nil {
		return sc.Steps(p)
	}
	if sc.Stream {
		return gollmiver.Collect(p.Stream(context.Background(), sc.Req()))
	}
	return p.Complete(context.Background(), sc.Req())
}

// Suite describes how a driver runs the scenarios.
type Suite struct {
	// Dir holds the fixtures, relative to the test's package directory,
	// e.g. "testdata/recorded/openai".
	Dir string

	// Skip names scenarios this provider can't run.
	Skip []string

	// Extra adds provider-specific scenarios.
	Extra []Scenario

	// Live builds the provider for recording, sending through client.
	Live func(t *testing.T, client *http.Client) gollmiver.Provider

	// Offline builds the provider against a fixture server at baseURL.
	Offline func(t *testing.T, baseURL string) gollmiver.Provider
}

func (s Suite) scenarios() []Scenario {
	all := append(slices.Clone(Scenarios), s.Extra...)
	return slices.DeleteFunc(all, func(sc Scenario) bool { return slices.Contains(s.Skip, sc.Name) })
}

func (s Suite) fixture(sc Scenario) string {
	ext := ".json"
	if sc.Stream {
		ext = ".sse"
	}
	return filepath.Join(s.Dir, sc.Name+ext)
}

// Record runs the scenarios live and saves the replies. It skips unless
// recording is enabled.
func (s Suite) Record(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	for _, sc := range s.scenarios() {
		t.Run(sc.Name, func(t *testing.T) {
			r, err := Run(s.Live(t, record.Client(t, s.fixture(sc))), sc)
			sc.Check(t, r, err)
		})
	}
}

// Replay runs the scenarios against the saved replies.
func (s Suite) Replay(t *testing.T) {
	for _, sc := range s.scenarios() {
		t.Run(sc.Name, func(t *testing.T) {
			path := s.fixture(sc)
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("%v (run `mise run record`)", err)
			}
			var n atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				p := record.Nth(path, int(n.Add(1)))
				body, err := os.ReadFile(p)
				if err != nil {
					t.Errorf("no fixture for request %d: %v", n.Load(), err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				if strings.HasSuffix(p, ".sse") {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				w.WriteHeader(record.Status(t, p))
				_, _ = w.Write(body)
			}))
			defer ts.Close()
			r, err := Run(s.Offline(t, ts.URL), sc)
			sc.Check(t, r, err)
		})
	}
}
