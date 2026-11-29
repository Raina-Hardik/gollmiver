package probe_test

import (
	"context"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
	"github.com/agnisys/gollmiver/probe"
	_ "github.com/agnisys/gollmiver/provider/anthropic"
	_ "github.com/agnisys/gollmiver/provider/moonshot"
	_ "github.com/agnisys/gollmiver/provider/openai"
)

// TestLiveProbes runs the probes against real providers when recording is
// on (`mise run record`), and logs what they observe next to what the
// matrix declares.
func TestLiveProbes(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to probe live providers")
	}
	for _, tc := range []struct {
		driver, model string
		keys          []string
	}{
		{"openai", "gpt-5.4-nano", []string{"OPENAI_API_KEY"}},
		{"anthropic", "claude-haiku-5-5", []string{"ANTHROPIC_API_KEY"}},
		{"moonshot", "kimi-k2.6", []string{"MOONSHOT_API_KEY", "MOONSHOTAI_API_KEY"}},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			p, err := gollmiver.New(gollmiver.Config{Driver: tc.driver, Model: tc.model, APIKey: record.Key(t, tc.keys...)})
			if err != nil {
				t.Fatal(err)
			}
			if err := probe.Reachable(context.Background(), p); err != nil {
				t.Fatal(err)
			}
			results := probe.Run(context.Background(), p, probe.Builtin()...)
			for _, r := range results {
				t.Logf("%-18s supported=%-5v %s", r.Probe, r.Supported, r.Detail)
			}
			t.Logf("declared %+v", p.Capabilities())
			t.Logf("observed %+v", probe.Observed(results))
		})
	}
}
