// Package quirk holds gollmiver's built-in quirks. Drivers import it, so
// these quirks are always registered.
package quirk

import (
	"encoding/json"
	"fmt"

	"github.com/agnisys/gollmiver"
)

func init() {
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-temperature",
		Fallback: true,
		Before:   noTemperature,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-top-p",
		Fallback: true,
		Before:   drop("top_p", func(r *gollmiver.Request) **float64 { return &r.TopP }),
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-seed",
		Fallback: true,
		Before:   drop("seed", func(r *gollmiver.Request) **int64 { return &r.Seed }),
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-stop",
		Fallback: true,
		Before:   dropStop,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "sampling-needs-effort-none",
		Fallback: true,
		Before:   samplingNeedsEffortNone,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-forced-tool-choice",
		Fallback: true,
		Before:   noForcedToolChoice,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:    "drop-rejected-param",
		Recover: dropRejectedParam,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "no-tool-choice",
		Fallback: true,
		Before:   noToolChoice,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "clamp-temperature",
		Fallback: true,
		Before:   clampTemperature,
	})
	gollmiver.RegisterQuirk(gollmiver.Quirk{
		Name:     "default-max-tokens",
		Fallback: true,
		Before:   defaultMaxTokens,
	})
}

// drop returns a Before hook that removes a param the model rejects.
func drop[T any](param string, field func(*gollmiver.Request) **T) func(*gollmiver.Request, gollmiver.ModelSpec) []gollmiver.Adjustment {
	return func(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
		p := field(req)
		if *p == nil {
			return nil
		}
		from := **p
		*p = nil
		return []gollmiver.Adjustment{{Param: param, From: from, Reason: "the model rejects " + param}}
	}
}

// clampTemperature lowers temperature to the model's MaxTemperature.
func clampTemperature(req *gollmiver.Request, spec gollmiver.ModelSpec) []gollmiver.Adjustment {
	if req.Temperature == nil || spec.MaxTemperature == nil || *req.Temperature <= *spec.MaxTemperature {
		return nil
	}
	from := *req.Temperature
	req.Temperature = new(*spec.MaxTemperature)
	return []gollmiver.Adjustment{{
		Param:  "temperature",
		From:   from,
		To:     *spec.MaxTemperature,
		Reason: fmt.Sprintf("the model accepts at most %g", *spec.MaxTemperature),
	}}
}

// defaultMaxTokens sets an unset max_tokens to the model's MaxOutputTokens,
// for providers that require it. It runs only with fallback on.
func defaultMaxTokens(req *gollmiver.Request, spec gollmiver.ModelSpec) []gollmiver.Adjustment {
	if req.MaxTokens != nil || spec.MaxOutputTokens == 0 {
		return nil
	}
	req.MaxTokens = new(spec.MaxOutputTokens)
	return []gollmiver.Adjustment{{
		Param:  "max_tokens",
		To:     spec.MaxOutputTokens,
		Reason: "the provider requires max_tokens; used the model's maximum",
	}}
}

// dropStop removes stop sequences the model rejects.
func dropStop(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	if req.Stop == nil {
		return nil
	}
	from := req.Stop
	req.Stop = nil
	return []gollmiver.Adjustment{{Param: "stop", From: from, Reason: "the model rejects stop"}}
}

// samplingNeedsEffortNone drops temperature and top_p unless the effective
// reasoning effort is "none", for models that accept sampling params only
// without reasoning.
func samplingNeedsEffortNone(req *gollmiver.Request, spec gollmiver.ModelSpec) []gollmiver.Adjustment {
	effort := spec.DefaultEffort
	if req.Reasoning != nil && req.Reasoning.Effort != "" {
		effort = req.Reasoning.Effort
	}
	if effort == "none" {
		return nil
	}
	reason := "the model accepts it only with reasoning effort none"
	var adj []gollmiver.Adjustment
	if req.Temperature != nil && !isFixed(req.Temperature, spec) {
		adj = append(adj, gollmiver.Adjustment{Param: "temperature", From: *req.Temperature, Reason: reason})
		req.Temperature = nil
	}
	if req.TopP != nil {
		adj = append(adj, gollmiver.Adjustment{Param: "top_p", From: *req.TopP, Reason: reason})
		req.TopP = nil
	}
	return adj
}

// noForcedToolChoice turns a required or named tool choice into auto, for
// models that only accept auto and none.
func noForcedToolChoice(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	tc := req.ToolChoice
	if tc == nil || (tc.Mode != gollmiver.ToolChoiceRequired && tc.Mode != gollmiver.ToolChoiceTool) {
		return nil
	}
	from := string(tc.Mode)
	if tc.Mode == gollmiver.ToolChoiceTool {
		from += ":" + tc.Name
	}
	req.ToolChoice = &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceAuto}
	return []gollmiver.Adjustment{{Param: "tool_choice", From: from, To: "auto", Reason: "the model does not accept forced tool choice"}}
}

// dropRejectedParam drops a sampling param that an OpenAI-style 400 names in
// its error.param, so the request can be sent again. It covers models the
// matrix does not know yet.
func dropRejectedParam(req *gollmiver.Request, _ gollmiver.ModelSpec, rejected *gollmiver.Error) []gollmiver.Adjustment {
	if rejected.StatusCode != 400 {
		return nil
	}
	var body struct {
		Error struct {
			Param string `json:"param"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(rejected.Body), &body) != nil {
		return nil
	}
	param := body.Error.Param
	reason := "the provider rejected " + param
	var from any
	switch param {
	case "temperature":
		if req.Temperature != nil {
			from, req.Temperature = *req.Temperature, nil
		}
	case "top_p":
		if req.TopP != nil {
			from, req.TopP = *req.TopP, nil
		}
	case "seed":
		if req.Seed != nil {
			from, req.Seed = *req.Seed, nil
		}
	case "stop":
		if req.Stop != nil {
			from, req.Stop = req.Stop, nil
		}
	}
	if from == nil {
		return nil
	}
	return []gollmiver.Adjustment{{Param: param, From: from, Reason: reason}}
}

// noTemperature drops temperature, except the model's FixedTemperature,
// which passes as is.
func noTemperature(req *gollmiver.Request, spec gollmiver.ModelSpec) []gollmiver.Adjustment {
	if req.Temperature == nil || isFixed(req.Temperature, spec) {
		return nil
	}
	from := *req.Temperature
	req.Temperature = nil
	return []gollmiver.Adjustment{{Param: "temperature", From: from, Reason: "the model rejects temperature"}}
}

func isFixed(t *float64, spec gollmiver.ModelSpec) bool {
	return spec.FixedTemperature != nil && *t == *spec.FixedTemperature
}

// noToolChoice drops tool_choice, for servers that mishandle it.
func noToolChoice(req *gollmiver.Request, _ gollmiver.ModelSpec) []gollmiver.Adjustment {
	if req.ToolChoice == nil {
		return nil
	}
	from := string(req.ToolChoice.Mode)
	req.ToolChoice = nil
	return []gollmiver.Adjustment{{Param: "tool_choice", From: from, Reason: "the server mishandles tool_choice"}}
}
