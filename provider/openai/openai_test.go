package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/openai"
)

const recordModel = "gpt-5.4-nano"

var suite = conformance.Suite{
	Dir: "testdata/recorded",
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		return newOpenAI(t, gollmiver.Config{Model: recordModel, APIKey: record.Key(t, "OPENAI_API_KEY"), HTTPClient: client})
	},
	Offline: func(t *testing.T, baseURL string) gollmiver.Provider {
		return newOpenAI(t, gollmiver.Config{BaseURL: baseURL, Model: recordModel})
	},
}

func TestRecord(t *testing.T)   { suite.Record(t) }
func TestRecorded(t *testing.T) { suite.Replay(t) }

func newOpenAI(t *testing.T, cfg gollmiver.Config) gollmiver.Provider {
	t.Helper()
	p, err := openai.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRegistered(t *testing.T) {
	p, err := gollmiver.New(gollmiver.Config{Driver: "openai", Model: "gpt-4.1"})
	if err != nil {
		t.Fatal(err)
	}
	if c := p.Capabilities(); !c.Tools || !c.Vision || c.StructuredOutput != gollmiver.StructuredStrict || c.Reasoning {
		t.Errorf("gpt-4.1 capabilities = %+v", c)
	}
}

func TestMatrix(t *testing.T) {
	strict := []string{"no-temperature", "no-top-p", "no-stop", "drop-rejected-param"}
	hybrid := []string{"sampling-needs-effort-none", "no-stop", "drop-rejected-param"}
	classic := []string{"drop-rejected-param"}
	for model, want := range map[string]struct {
		quirks    []string
		effort    string
		reasoning bool
	}{
		"gpt-4.1-mini":           {classic, "", false},
		"gpt-4o":                 {classic, "", false},
		"o3":                     {strict, "", true},
		"chat-latest":            {strict, "", true},
		"gpt-5-nano":             {strict, "", true},
		"gpt-5.1":                {hybrid, "none", true},
		"gpt-5.4-mini":           {hybrid, "none", true},
		"gpt-5.5":                {hybrid, "", true},
		"gpt-5.6-terra":          {hybrid, "", true},
		"gpt-6-luna":             {hybrid, "", true},
		"gpt-6-sol":              {hybrid, "", true},
		"gpt-6.1-terra":          {hybrid, "", true},
		"gpt-6-astra":            {strict, "", true},
		"gpt-6.1-sol":            {strict, "", true},
		"gpt-6.2-sol":            {strict, "", true},
		"gpt-6.2-astra":          {strict, "", true},
		"gpt-6.1-sol-healthcare": {strict, "", true},
	} {
		s, err := gollmiver.Spec(openai.Name, model)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.Quirks, want.quirks) || s.DefaultEffort != want.effort || s.Reasoning != want.reasoning {
			t.Errorf("%s: quirks %v, effort %q, reasoning %v; want %v, %q, %v",
				model, s.Quirks, s.DefaultEffort, s.Reasoning, want.quirks, want.effort, want.reasoning)
		}
	}
}

// capture serves a canned reply and keeps the last request body.
func capture(t *testing.T) (*map[string]any, string) {
	t.Helper()
	return captureFile(t, "testdata/recorded/complete.json")
}

func captureFile(t *testing.T, path string) (*map[string]any, string) {
	t.Helper()
	reply, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write(reply)
	}))
	t.Cleanup(ts.Close)
	return &body, ts.URL
}

func TestSendsMaxCompletionTokens(t *testing.T) {
	body, url := capture(t)
	p := newOpenAI(t, gollmiver.Config{BaseURL: url, Model: "gpt-4.1"})
	req := gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}, MaxTokens: new(50)}
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if (*body)["max_completion_tokens"] != 50.0 || (*body)["max_tokens"] != nil {
		t.Errorf("body = %v", *body)
	}
}

func TestSamplingRules(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for _, tc := range []struct {
		name     string
		model    string
		effort   string
		fallback bool
		wantErr  bool
		wantTemp bool
	}{
		{"classic keeps temperature", "gpt-4.1", "", false, false, true},
		{"5.4 defaults to effort none", "gpt-5.4-mini", "", false, false, true},
		{"5.4 with effort low refuses", "gpt-5.4-mini", "low", false, true, false},
		{"5.4 with effort low falls back", "gpt-5.4-mini", "low", true, false, false},
		{"5.5 needs explicit none", "gpt-5.5", "", false, true, false},
		{"5.5 with none keeps it", "gpt-5.5", "none", false, false, true},
		{"strict model refuses", "gpt-6.2-sol", "none", false, true, false},
		{"strict model falls back", "gpt-6.2-sol", "", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, url := capture(t)
			p := newOpenAI(t, gollmiver.Config{BaseURL: url, Model: tc.model, Fallback: tc.fallback, Logger: quiet})
			req := gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}, Temperature: new(0.3)}
			if tc.effort != "" {
				req.Reasoning = &gollmiver.ReasoningConfig{Effort: tc.effort}
			}
			_, err := p.Complete(context.Background(), req)
			if tc.wantErr {
				if !errors.Is(err, gollmiver.ErrUnsupported) || *body != nil {
					t.Errorf("err = %v, body = %v; want ErrUnsupported before sending", err, *body)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, sent := (*body)["temperature"]; sent != tc.wantTemp {
				t.Errorf("temperature sent = %v, want %v", sent, tc.wantTemp)
			}
		})
	}
}

func TestMatrixLimits(t *testing.T) {
	for model, want := range map[string]struct {
		maxOut  int
		efforts []string
		vision  bool
		so      gollmiver.StructuredOutput
	}{
		"gpt-4":             {4096, nil, false, gollmiver.StructuredNone},
		"gpt-3.5-turbo":     {4096, nil, false, gollmiver.StructuredJSON},
		"gpt-4o-mini":       {16384, nil, true, gollmiver.StructuredStrict},
		"gpt-4.1":           {32768, nil, true, gollmiver.StructuredStrict},
		"gpt-5-nano":        {128000, []string{"minimal", "low", "medium", "high"}, true, gollmiver.StructuredStrict},
		"gpt-5-chat-latest": {16384, []string{}, true, gollmiver.StructuredStrict},
		"gpt-5.4-mini":      {128000, []string{"none", "low", "medium", "high", "xhigh"}, true, gollmiver.StructuredStrict},
		"gpt-6.2-sol":       {128000, []string{"low", "medium", "high", "xhigh", "max"}, true, gollmiver.StructuredStrict},
		"o3-mini":           {100000, nil, false, gollmiver.StructuredStrict},
		"chat-latest":       {0, []string{"medium"}, true, gollmiver.StructuredStrict},
	} {
		s, err := gollmiver.Spec(openai.Name, model)
		if err != nil {
			t.Fatal(err)
		}
		if s.MaxOutputTokens != want.maxOut || !slices.Equal(s.ReasoningEfforts, want.efforts) || s.Vision != want.vision || s.StructuredOutput != want.so {
			t.Errorf("%s: max %d efforts %v vision %v so %q", model, s.MaxOutputTokens, s.ReasoningEfforts, s.Vision, s.StructuredOutput)
		}
	}
	if s, _ := gollmiver.Spec(openai.Name, "gpt-5-chat-latest"); s.Reasoning {
		t.Error("gpt-5-chat is not a reasoning model")
	}
}

func TestTemperatureOneOnReasoningModels(t *testing.T) {
	body, url := capture(t)
	p := newOpenAI(t, gollmiver.Config{BaseURL: url, Model: "gpt-6.2-sol"})
	req := gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}, Temperature: new(1.0)}
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if (*body)["temperature"] != 1.0 {
		t.Errorf("temperature 1 should be sent: %v", *body)
	}
	req.Reasoning = &gollmiver.ReasoningConfig{Effort: "minimal"}
	if _, err := p.Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("effort minimal on gpt-6: err = %v", err)
	}
}
