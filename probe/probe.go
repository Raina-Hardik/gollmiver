// Package probe checks what a provider actually does. Every probe sends
// real requests and costs tokens, so nothing here runs unless called.
//
//	if err := probe.Reachable(ctx, p); err != nil { ... }
//	results := probe.Run(ctx, p, probe.Builtin()...)
//	observed := probe.Observed(results)
package probe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/agnisys/gollmiver"
)

var (
	// ErrUnreachable means no reply arrived: network failure or timeout.
	ErrUnreachable = errors.New("probe: provider unreachable")

	// ErrAuth means the provider answered but refused the credential.
	ErrAuth = errors.New("probe: provider reachable, but the credential was refused")
)

// Reachable sends one small request. It returns nil when the provider
// answered, even with an error about the request itself; ErrUnreachable
// when nothing came back; ErrAuth when the key was refused. The returned
// error wraps the provider's.
func Reachable(ctx context.Context, p gollmiver.Provider) error {
	_, err := p.Complete(ctx, gollmiver.Request{
		Messages:  []gollmiver.Message{gollmiver.User("Reply with: ok")},
		MaxTokens: new(64),
	})
	if err == nil {
		return nil
	}
	var e *gollmiver.Error
	if !errors.As(err, &e) {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	switch e.Class() {
	case gollmiver.ClassNetwork, gollmiver.ClassTimeout, gollmiver.ClassCanceled:
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	case gollmiver.ClassAuth:
		return fmt.Errorf("%w: %w", ErrAuth, err)
	case gollmiver.ClassUnknown:
		if e.StatusCode == 0 {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
	}
	return nil
}

// Probe checks one capability.
type Probe interface {
	Name() string
	Run(ctx context.Context, p gollmiver.Provider) Result
}

// Result is one probe's outcome.
type Result struct {
	Probe     string
	Supported bool
	Detail    string // why not, or what was seen
	Err       error  // the call's error, if any
}

// Run runs probes in order.
func Run(ctx context.Context, p gollmiver.Provider, probes ...Probe) []Result {
	out := make([]Result, 0, len(probes))
	for _, pr := range probes {
		r := pr.Run(ctx, p)
		r.Probe = pr.Name()
		out = append(out, r)
	}
	return out
}

// Builtin returns the built-in probes: streaming, tools, structured
// output, seed and vision.
func Builtin() []Probe {
	return []Probe{Streaming, Tools, StructuredOutput, Seed, Vision}
}

// Observed turns results into capabilities. A probe that did not run
// leaves its capability false.
func Observed(results []Result) gollmiver.Capabilities {
	var c gollmiver.Capabilities
	c.StructuredOutput = gollmiver.StructuredNone
	for _, r := range results {
		if !r.Supported {
			continue
		}
		switch r.Probe {
		case Streaming.Name():
			c.Streaming = true
		case Tools.Name():
			c.Tools = true
		case StructuredOutput.Name():
			c.StructuredOutput = gollmiver.StructuredStrict
		case Seed.Name():
			c.Seed = true
		case Vision.Name():
			c.Vision = true
		}
	}
	return c
}

// Func makes a Probe from a function.
type Func struct {
	ProbeName string
	Fn        func(ctx context.Context, p gollmiver.Provider) Result
}

// Name returns the probe's name.
func (f Func) Name() string { return f.ProbeName }

// Run runs the probe.
func (f Func) Run(ctx context.Context, p gollmiver.Provider) Result { return f.Fn(ctx, p) }

func ask(text string) gollmiver.Request {
	return gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User(text)}, MaxTokens: new(1024)}
}

func failed(err error) Result { return Result{Detail: err.Error(), Err: err} }

// Streaming checks that a streamed reply arrives in pieces.
var Streaming Probe = Func{"streaming", func(ctx context.Context, p gollmiver.Provider) Result {
	chunks := 0
	for c, err := range p.Stream(ctx, ask("Count from one to five in words.")) {
		if err != nil {
			return failed(err)
		}
		if c.Text != "" {
			chunks++
		}
	}
	return Result{Supported: chunks > 1, Detail: fmt.Sprintf("%d text chunks", chunks)}
}}

// Tools checks that the model calls an offered tool.
var Tools Probe = Func{"tools", func(ctx context.Context, p gollmiver.Provider) Result {
	req := ask("What time is it in UTC? Use the tool.")
	req.Tools = []gollmiver.Tool{{
		Name: "get_time", Description: "Get the current time in a timezone.",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"tz": map[string]any{"type": "string"}}, "required": []string{"tz"}},
	}}
	r, err := p.Complete(ctx, req)
	if err != nil {
		return failed(err)
	}
	calls := r.Message.ToolCalls()
	if len(calls) == 0 {
		return Result{Detail: "no tool call"}
	}
	return Result{Supported: json.Valid([]byte(calls[0].Arguments)), Detail: calls[0].Arguments}
}}

// StructuredOutput checks that a strict schema is followed exactly.
var StructuredOutput Probe = Func{"structured_output", func(ctx context.Context, p gollmiver.Provider) Result {
	req := ask("Give the capital of France.")
	req.ResponseFormat = &gollmiver.ResponseFormat{Name: "answer", Strict: true, Schema: map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"capital": map[string]any{"type": "string"}},
		"required":             []string{"capital"},
		"additionalProperties": false,
	}}
	r, err := p.Complete(ctx, req)
	if err != nil {
		return failed(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(r.Text()), &out); err != nil || len(out) != 1 || out["capital"] == nil {
		return Result{Detail: "reply did not match the schema: " + r.Text()}
	}
	return Result{Supported: true}
}}

// Seed checks that a seed is accepted. It does not test determinism.
var Seed Probe = Func{"seed", func(ctx context.Context, p gollmiver.Provider) Result {
	req := ask("Reply with: ok")
	req.Seed = new(int64(42))
	if _, err := p.Complete(ctx, req); err != nil {
		return failed(err)
	}
	return Result{Supported: true}
}}

// A 1x1 red PNG.
var redPixel, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==")

// Vision checks that an image is accepted.
var Vision Probe = Func{"vision", func(ctx context.Context, p gollmiver.Provider) Result {
	req := ask("What color is this image? One word.")
	req.Messages[0].Parts = append(req.Messages[0].Parts, gollmiver.ImagePart{MediaType: "image/png", Data: redPixel})
	r, err := p.Complete(ctx, req)
	if err != nil {
		return failed(err)
	}
	return Result{Supported: true, Detail: r.Text()}
}}
