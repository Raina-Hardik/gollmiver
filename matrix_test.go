package gollmiver_test

import (
	"bytes"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/agnisys/gollmiver"
	_ "github.com/agnisys/gollmiver/quirk"
)

func init() {
	gollmiver.RegisterDefaults([]byte(`
[mtest."*"]
streaming = true
structured_output = "json"
quirks = ["no-seed"]

[mtest."gpt-*"]
vision = true

[mtest."gpt-6*"]
quirks = ["no-temperature"]
max_output_tokens = 4096

[mtest."meta-llama/*-Instruct"]
tools = true
`))
}

func spec(t *testing.T, model string, overrides ...*gollmiver.Matrix) gollmiver.ModelSpec {
	t.Helper()
	s, err := gollmiver.Spec("mtest", model, overrides...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSpecLayersBySpecificity(t *testing.T) {
	s := spec(t, "gpt-6-mini")
	if !s.Streaming || !s.Vision || s.StructuredOutput != gollmiver.StructuredJSON {
		t.Errorf("less specific entries lost: %+v", s)
	}
	if !slices.Equal(s.Quirks, []string{"no-temperature"}) || s.MaxOutputTokens != 4096 {
		t.Errorf("most specific entry did not win: %+v", s)
	}
	if s := spec(t, "gpt-4o"); !slices.Equal(s.Quirks, []string{"no-seed"}) {
		t.Errorf("gpt-4o quirks = %v, want [no-seed]", s.Quirks)
	}
}

func TestSpecPatternsAreCaseSensitiveAndSpanSlashes(t *testing.T) {
	if !spec(t, "meta-llama/Llama-3.3-70B-Instruct").Tools {
		t.Error("* should match across /")
	}
	if spec(t, "Meta-Llama/Llama-3.3-70B-Instruct").Tools {
		t.Error("patterns should be case-sensitive")
	}
}

func TestSpecUnknownDriverIsEmpty(t *testing.T) {
	s, err := gollmiver.Spec("no-such-driver", "m")
	if err != nil || s.Streaming || s.StructuredOutput != gollmiver.StructuredNone {
		t.Errorf("got %+v, %v; want empty spec", s, err)
	}
}

func TestOverridesWin(t *testing.T) {
	user, err := gollmiver.ParseMatrix([]byte(`
[mtest."*"]
vision = false
max_temperature = 0.6
quirks = ["clamp-temperature"]
`))
	if err != nil {
		t.Fatal(err)
	}
	s := spec(t, "gpt-6-mini", user)
	if s.Vision {
		t.Error("user override did not beat a more specific default")
	}
	if s.MaxTemperature == nil || *s.MaxTemperature != 0.6 {
		t.Errorf("MaxTemperature = %v, want 0.6", s.MaxTemperature)
	}
	if !slices.Equal(s.Quirks, []string{"clamp-temperature"}) {
		t.Errorf("quirks = %v, want override to replace", s.Quirks)
	}
}

func TestParseMatrixErrors(t *testing.T) {
	for name, src := range map[string]string{
		"unknown key":  `[d."*"]` + "\nvisoin = true",
		"bad level":    `[d."*"]` + "\nstructured_output = \"sometimes\"",
		"invalid toml": `[d."*"`,
		"wrong type":   `[d."*"]` + "\nvision = \"yes\"",
	} {
		if _, err := gollmiver.ParseMatrix([]byte(src)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestSpecUnknownQuirk(t *testing.T) {
	m, _ := gollmiver.ParseMatrix([]byte(`[mtest."*"]` + "\nquirks = [\"no-such-quirk\"]"))
	if _, err := gollmiver.Spec("mtest", "x", m); err == nil {
		t.Error("want error for an unregistered quirk")
	}
}

func TestApplyQuirksRecordsChanges(t *testing.T) {
	req := gollmiver.Request{Temperature: new(0.9), Seed: new(int64(7))}
	s := gollmiver.ModelSpec{Quirks: []string{"no-temperature", "no-seed"}}
	adj, err := gollmiver.ApplyQuirks(&req, s, true, discard)
	if err != nil {
		t.Fatal(err)
	}
	if req.Temperature != nil || req.Seed != nil {
		t.Errorf("params not dropped: %+v", req)
	}
	if len(adj) != 2 || adj[0].Quirk != "no-temperature" || adj[0].From != 0.9 || adj[1].Quirk != "no-seed" {
		t.Errorf("adjustments = %+v", adj)
	}
}

var discard = slog.New(slog.DiscardHandler)

func TestApplyQuirksLeavesUnsetAlone(t *testing.T) {
	s := gollmiver.ModelSpec{Quirks: []string{"no-temperature", "clamp-temperature"}, MaxTemperature: new(0.6)}
	for _, fallback := range []bool{false, true} {
		var req gollmiver.Request
		if adj, err := gollmiver.ApplyQuirks(&req, s, fallback, discard); err != nil || len(adj) != 0 || req.Temperature != nil {
			t.Errorf("fallback=%v: quirks touched unset fields: %+v %v", fallback, adj, err)
		}
	}
}

func TestFallbackOffRefusesChanges(t *testing.T) {
	s := gollmiver.ModelSpec{Quirks: []string{"no-temperature"}}
	req := gollmiver.Request{Temperature: new(0.9)}
	_, err := gollmiver.ApplyQuirks(&req, s, false, discard)
	if !errors.Is(err, gollmiver.ErrUnsupported) || !strings.Contains(err.Error(), "temperature") {
		t.Errorf("err = %v, want ErrUnsupported naming temperature", err)
	}
	if req.Temperature == nil || *req.Temperature != 0.9 {
		t.Error("the refused quirk changed the request")
	}
}

func TestClampTemperature(t *testing.T) {
	req := gollmiver.Request{Temperature: new(0.9)}
	s := gollmiver.ModelSpec{Quirks: []string{"clamp-temperature"}, MaxTemperature: new(0.6)}
	adj, _ := gollmiver.ApplyQuirks(&req, s, true, discard)
	if *req.Temperature != 0.6 || len(adj) != 1 || adj[0].To != 0.6 {
		t.Errorf("temperature %v, adjustments %+v", *req.Temperature, adj)
	}
}

func TestFallbackQuirksAreGatedAndWarn(t *testing.T) {
	s := gollmiver.ModelSpec{Quirks: []string{"default-max-tokens"}, MaxOutputTokens: 4096}

	var off gollmiver.Request
	if _, err := gollmiver.ApplyQuirks(&off, s, false, nil); !errors.Is(err, gollmiver.ErrMissingParam) || off.MaxTokens != nil {
		t.Errorf("fallback off: err = %v, max_tokens = %v; want ErrMissingParam and no change", err, off.MaxTokens)
	}

	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	var on gollmiver.Request
	adj, _ := gollmiver.ApplyQuirks(&on, s, true, log)
	if on.MaxTokens == nil || *on.MaxTokens != 4096 || len(adj) != 1 {
		t.Errorf("fallback quirk did not fill max_tokens: %+v", adj)
	}
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "default-max-tokens") {
		t.Errorf("no warning logged: %q", buf.String())
	}
}

func TestRecoverQuirks(t *testing.T) {
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name: "test-drop-seed-on-reject",
		Recover: func(req *gollmiver.Request, _ gollmiver.ModelSpec, rejected *gollmiver.Error) []gollmiver.Adjustment {
			if rejected.StatusCode != 400 || req.Seed == nil {
				return nil
			}
			req.Seed = nil
			return []gollmiver.Adjustment{{Param: "seed", Reason: "rejected"}}
		},
	})
	s := gollmiver.ModelSpec{Quirks: []string{"test-drop-seed-on-reject"}}
	req := gollmiver.Request{Seed: new(int64(1))}
	if adj, _ := gollmiver.ApplyQuirks(&req, s, true, nil); len(adj) != 0 {
		t.Error("a Recover-only quirk ran before sending")
	}
	adj := gollmiver.RecoverQuirks(&req, s, &gollmiver.Error{StatusCode: 400, Err: errors.New("bad seed")}, nil)
	if req.Seed != nil || len(adj) != 1 || adj[0].Quirk != "test-drop-seed-on-reject" {
		t.Errorf("recover failed: %+v %+v", req, adj)
	}
}

func TestRegisterQuirkPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("want panic for a quirk with no hooks")
		}
	}()
	gollmiver.RegisterQuirk(gollmiver.Quirk{Name: "empty"})
}

func TestCheckEffort(t *testing.T) {
	s := gollmiver.ModelSpec{ReasoningEfforts: []string{"low", "high"}}
	req := gollmiver.Request{Reasoning: &gollmiver.ReasoningConfig{Effort: "medium"}}
	if _, err := gollmiver.CheckEffort(&req, s, false, nil); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
	adj, err := gollmiver.CheckEffort(&req, s, true, discard)
	if err != nil || len(adj) != 1 || req.Reasoning.Effort != "" {
		t.Errorf("fallback: adj %+v err %v reasoning %+v", adj, err, req.Reasoning)
	}
	ok := gollmiver.Request{Reasoning: &gollmiver.ReasoningConfig{Effort: "high"}}
	if adj, err := gollmiver.CheckEffort(&ok, s, false, nil); err != nil || adj != nil {
		t.Errorf("allowed effort: %v %v", adj, err)
	}
}

func TestFixedTemperaturePasses(t *testing.T) {
	s := gollmiver.ModelSpec{Quirks: []string{"no-temperature"}, FixedTemperature: new(1.0)}
	req := gollmiver.Request{Temperature: new(1.0)}
	if adj, err := gollmiver.ApplyQuirks(&req, s, false, nil); err != nil || len(adj) != 0 || req.Temperature == nil {
		t.Errorf("temperature 1 should pass: %v %v", adj, err)
	}
	req.Temperature = new(0.5)
	if _, err := gollmiver.ApplyQuirks(&req, s, false, nil); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("temperature 0.5 should be refused: %v", err)
	}
}
