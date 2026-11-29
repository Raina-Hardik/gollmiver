package openaicompat_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// The compat driver is recorded against Moonshot, a real OpenAI-compatible
// API. Run `mise run record` to refresh the fixtures.
const (
	recordBaseURL = "https://api.moonshot.ai/v1"
	recordModel   = "kimi-k2.6"
	recordDir     = "recorded/moonshot" // under testdata/
)

type scenario struct {
	name   string
	stream bool
	req    func() gollmiver.Request
	check  func(t *testing.T, r *gollmiver.Response, err error)
}

var weatherTool = gollmiver.Tool{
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

func askWeather() gollmiver.Request {
	r := ask("What's the weather in Paris right now? Use the tool.")
	r.Tools = []gollmiver.Tool{weatherTool}
	return r
}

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
	if r.FinishReason != gollmiver.FinishToolCalls || len(r.Message.ToolCalls) == 0 {
		t.Fatalf("response = %+v", r)
	}
	c := r.Message.ToolCalls[0]
	if c.ID == "" || c.Name != "get_weather" || !json.Valid([]byte(c.Arguments)) {
		t.Errorf("tool call = %+v", c)
	}
}

var scenarios = []scenario{
	{name: "complete", req: func() gollmiver.Request { return ask("Reply with one short friendly sentence.") }, check: wantText},
	{name: "stream", stream: true, req: func() gollmiver.Request { return ask("Reply with one short friendly sentence.") }, check: wantText},
	{name: "tools", req: askWeather, check: wantWeatherCall},
	{name: "stream_tools", stream: true, req: askWeather, check: wantWeatherCall},
	{
		name: "json",
		req: func() gollmiver.Request {
			r := ask(`Return a JSON object with the key "ok" set to true.`)
			r.ResponseFormat = &gollmiver.ResponseFormat{}
			return r
		},
		check: func(t *testing.T, r *gollmiver.Response, err error) {
			wantText(t, r, err)
			if !json.Valid([]byte(r.Text())) {
				t.Errorf("not JSON: %q", r.Text())
			}
		},
	},
	{
		name: "error_model",
		req: func() gollmiver.Request {
			r := ask("hi")
			r.Model = "no-such-model"
			return r
		},
		check: func(t *testing.T, r *gollmiver.Response, err error) {
			var e *gollmiver.Error
			if !errors.As(err, &e) || e.StatusCode < 400 || e.Message == "" || e.Body == "" {
				t.Errorf("err = %v", err)
			}
		},
	},
}

func run(p gollmiver.Provider, sc scenario) (*gollmiver.Response, error) {
	if sc.stream {
		return gollmiver.Collect(p.Stream(context.Background(), sc.req()))
	}
	return p.Complete(context.Background(), sc.req())
}

func fixture(sc scenario) string {
	ext := ".json"
	if sc.stream {
		ext = ".sse"
	}
	return filepath.Join(recordDir, sc.name+ext)
}

func TestRecord(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	key := record.Key(t, "MOONSHOT_API_KEY", "MOONSHOTAI_API_KEY")
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			p, err := openaicompat.New(gollmiver.Config{
				BaseURL: recordBaseURL, Model: recordModel, APIKey: key,
				HTTPClient: record.Client(t, filepath.Join("testdata", fixture(sc))),
			})
			if err != nil {
				t.Fatal(err)
			}
			r, err := run(p, sc)
			sc.check(t, r, err)
		})
	}
}

func TestRecorded(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			path := fixture(sc)
			_, ts := newServer(t, reply{status: record.Status(t, filepath.Join("testdata", path)), fixture: path})
			p, err := openaicompat.New(gollmiver.Config{BaseURL: ts.URL + "/v1", Model: recordModel})
			if err != nil {
				t.Fatal(err)
			}
			r, err := run(p, sc)
			sc.check(t, r, err)
		})
	}
}
