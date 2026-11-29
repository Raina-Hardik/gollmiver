package moonshot_test

import (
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
	if s.StructuredOutput != gollmiver.StructuredSchema || len(s.Quirks) != 2 {
		t.Errorf("spec = %+v", s)
	}
}
