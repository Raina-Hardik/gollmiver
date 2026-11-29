package openrouter_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/openrouter"
)

const recordModel = "openai/gpt-5.4-nano"

var suite = conformance.Suite{
	Dir: "testdata/recorded",
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		return newOpenRouter(t, gollmiver.Config{Model: recordModel, APIKey: record.Key(t, "OPENROUTER_API_KEY"), HTTPClient: client})
	},
	Offline: func(t *testing.T, baseURL string) gollmiver.Provider {
		return newOpenRouter(t, gollmiver.Config{BaseURL: baseURL, Model: recordModel})
	},
}

func newOpenRouter(t *testing.T, cfg gollmiver.Config) gollmiver.Provider {
	t.Helper()
	p, err := openrouter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecord(t *testing.T)   { suite.Record(t) }
func TestRecorded(t *testing.T) { suite.Replay(t) }

func TestHeaders(t *testing.T) {
	c := conformance.NewCapture(t, "testdata/recorded/complete.json")
	p := newOpenRouter(t, gollmiver.Config{
		Model: recordModel, APIKey: "k", HTTPClient: c.Client(),
		Options: map[string]any{"headers": map[string]string{"X-Title": "gollmiver tests"}},
	})
	if _, err := p.Complete(context.Background(), gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}}); err != nil {
		t.Fatal(err)
	}
	h := c.Request.Header
	if h.Get("X-Title") != "gollmiver tests" || h.Get("Authorization") != "Bearer k" || c.Request.URL.Host != "openrouter.ai" {
		t.Errorf("request = %s %v", c.Request.URL, h)
	}
}
