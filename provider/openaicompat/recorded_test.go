package openaicompat_test

import (
	"net/http"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// The plain driver is recorded against Moonshot, a real OpenAI-compatible
// API.
const recordModel = "kimi-k2.6"

var suite = conformance.Suite{
	Dir: "testdata/recorded/moonshot",
	// Moonshot accepts json_schema but does not enforce it: it replied with
	// fenced JSON (recorded 2026-11-30). The openai driver covers strict JSON.
	Skip: []string{"json"},
	Live: func(t *testing.T, client *http.Client) gollmiver.Provider {
		return newCompat(t, gollmiver.Config{
			BaseURL:    "https://api.moonshot.ai/v1",
			Model:      recordModel,
			APIKey:     record.Key(t, "MOONSHOT_API_KEY", "MOONSHOTAI_API_KEY"),
			HTTPClient: client,
		})
	},
	Offline: func(t *testing.T, baseURL string) gollmiver.Provider {
		return newCompat(t, gollmiver.Config{BaseURL: baseURL, Model: recordModel})
	},
}

func newCompat(t *testing.T, cfg gollmiver.Config) gollmiver.Provider {
	t.Helper()
	p, err := openaicompat.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecord(t *testing.T)   { suite.Record(t) }
func TestRecorded(t *testing.T) { suite.Replay(t) }
