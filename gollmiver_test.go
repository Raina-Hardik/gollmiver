package gollmiver_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/agnisys/gollmiver"
)

// fake is a minimal driver used to exercise the core contract.
type fake struct {
	cfg       gollmiver.Config
	sends     int  // how many requests were "sent"
	closed    bool // whether the last stream released its connection
	preflight error
}

func (f *fake) Name() string                         { return f.cfg.Name }
func (f *fake) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{Streaming: true} }
func (f *fake) Complete(ctx context.Context, req gollmiver.Request) (*gollmiver.Response, error) {
	return gollmiver.Collect(f.Stream(ctx, req))
}

func (f *fake) Stream(_ context.Context, req gollmiver.Request) gollmiver.Stream {
	return gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		if f.preflight != nil {
			yield(gollmiver.Chunk{}, &gollmiver.Error{Driver: "fake", Err: f.preflight})
			return
		}
		f.sends++
		f.closed = false
		defer func() { f.closed = true }()
		words := []string{"hello", " ", "world"}
		for _, w := range words {
			if !yield(gollmiver.Chunk{Text: w}, nil) {
				return
			}
		}
		yield(gollmiver.Chunk{Response: &gollmiver.Response{
			Message:      gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{gollmiver.TextPart{Text: strings.Join(words, "")}}},
			FinishReason: gollmiver.FinishStop,
			Model:        req.Model,
		}}, nil)
	})
}

var last *fake

func init() {
	gollmiver.Register("fake", func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		last = &fake{cfg: cfg}
		return last, nil
	})
}

func TestNewDefaults(t *testing.T) {
	p, err := gollmiver.New(gollmiver.Config{Driver: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != "fake" {
		t.Errorf("Name = %q, want driver name", p.Name())
	}
	if last.cfg.HTTPClient == nil || last.cfg.Logger == nil {
		t.Error("New did not default HTTPClient and Logger")
	}
	if !slices.Contains(gollmiver.Drivers(), "fake") {
		t.Errorf("Drivers() = %v, missing fake", gollmiver.Drivers())
	}
}

func TestNewErrors(t *testing.T) {
	if _, err := gollmiver.New(gollmiver.Config{}); err == nil {
		t.Error("empty Driver: want error")
	}
	_, err := gollmiver.New(gollmiver.Config{Driver: "nope"})
	if !errors.Is(err, gollmiver.ErrUnknownDriver) {
		t.Errorf("unknown driver: err = %v, want ErrUnknownDriver", err)
	}
}

func TestRegisterPanics(t *testing.T) {
	f := func(gollmiver.Config) (gollmiver.Provider, error) { return nil, nil }
	for name, call := range map[string]func(){
		"duplicate":   func() { gollmiver.Register("fake", f) },
		"empty name":  func() { gollmiver.Register("", f) },
		"nil factory": func() { gollmiver.Register("nil-factory", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("want panic")
				}
			}()
			call()
		})
	}
}

func TestComplete(t *testing.T) {
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	r, err := p.Complete(context.Background(), gollmiver.Request{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text() != "hello world" || r.Model != "m" {
		t.Errorf("got %q from %q", r.Text(), r.Model)
	}
}

func TestStreamLastChunkCarriesResponse(t *testing.T) {
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	var text string
	var final *gollmiver.Response
	for c, err := range p.Stream(context.Background(), gollmiver.Request{}) {
		if err != nil {
			t.Fatal(err)
		}
		text += c.Text
		final = c.Response
	}
	if final == nil || final.Text() != text {
		t.Errorf("final response %v does not match streamed text %q", final, text)
	}
}

func TestStreamSingleUse(t *testing.T) {
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	s := p.Stream(context.Background(), gollmiver.Request{})
	if _, err := gollmiver.Collect(s); err != nil {
		t.Fatal(err)
	}
	_, err := gollmiver.Collect(s)
	if !errors.Is(err, gollmiver.ErrStreamConsumed) {
		t.Errorf("second range: err = %v, want ErrStreamConsumed", err)
	}
	if last.sends != 1 {
		t.Errorf("sent %d requests, want 1", last.sends)
	}
}

func TestStreamEarlyBreakCloses(t *testing.T) {
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	for _, err := range p.Stream(context.Background(), gollmiver.Request{}) {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if !last.closed {
		t.Error("breaking early did not close the stream")
	}
}

func TestStreamPreflightError(t *testing.T) {
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	last.preflight = gollmiver.ErrUnsupported
	n := 0
	for c, err := range p.Stream(context.Background(), gollmiver.Request{}) {
		n++
		if !errors.Is(err, gollmiver.ErrUnsupported) || c != (gollmiver.Chunk{}) {
			t.Errorf("first yield = (%v, %v), want zero chunk and ErrUnsupported", c, err)
		}
	}
	if n != 1 {
		t.Errorf("yielded %d times, want 1", n)
	}
	if last.sends != 0 {
		t.Error("request was sent despite a preflight error")
	}
}

func TestCollectIncomplete(t *testing.T) {
	empty := gollmiver.Stream(func(func(gollmiver.Chunk, error) bool) {})
	if _, err := gollmiver.Collect(empty); !errors.Is(err, gollmiver.ErrIncompleteStream) {
		t.Errorf("err = %v, want ErrIncompleteStream", err)
	}
}

func TestErrorCarriesWire(t *testing.T) {
	var err error = &gollmiver.Error{
		Driver:     "fake",
		StatusCode: 400,
		Message:    "max_tokens required",
		Wire:       gollmiver.Wire{Sent: map[string]any{"temperature": 0.2}},
		Err:        gollmiver.ErrMissingParam,
	}
	var e *gollmiver.Error
	if !errors.As(err, &e) || e.Wire.Sent["temperature"] != 0.2 {
		t.Fatal("errors.As lost the Wire report")
	}
	if !errors.Is(err, gollmiver.ErrMissingParam) {
		t.Error("Unwrap does not reach ErrMissingParam")
	}
	want := "gollmiver: fake: HTTP 400: max_tokens required: gollmiver: missing required parameter"
	if err.Error() != want {
		t.Errorf("Error() = %q\nwant      %q", err.Error(), want)
	}
}

type tag struct {
	gollmiver.Provider
	name string
	log  *[]string
}

func (t tag) Name() string { *t.log = append(*t.log, t.name); return t.Provider.Name() }

func TestWrapOrder(t *testing.T) {
	var log []string
	mw := func(name string) gollmiver.Middleware {
		return func(p gollmiver.Provider) gollmiver.Provider { return tag{p, name, &log} }
	}
	p, _ := gollmiver.New(gollmiver.Config{Driver: "fake"})
	gollmiver.Wrap(p, mw("outer"), mw("inner")).Name()
	if !slices.Equal(log, []string{"outer", "inner"}) {
		t.Errorf("call order = %v, want [outer inner]", log)
	}
}

func TestMessageText(t *testing.T) {
	m := gollmiver.Message{Parts: []gollmiver.Part{
		gollmiver.ReasoningPart{Text: "thinking"},
		gollmiver.TextPart{Text: "a"},
		gollmiver.ImagePart{URL: "x"},
		gollmiver.TextPart{Text: "b"},
	}}
	if m.Text() != "ab" {
		t.Errorf("Text() = %q, want text parts only", m.Text())
	}
}

func TestToolCallsKeepOrder(t *testing.T) {
	m := gollmiver.Message{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
		gollmiver.ReasoningPart{Signature: "s1"},
		gollmiver.ToolCall{ID: "a", Name: "f"},
		gollmiver.ReasoningPart{Signature: "s2"},
		gollmiver.ToolCall{ID: "b", Name: "g"},
	}}
	calls := m.ToolCalls()
	if len(calls) != 2 || calls[0].ID != "a" || calls[1].ID != "b" {
		t.Errorf("ToolCalls() = %+v", calls)
	}
	if _, ok := m.Parts[2].(gollmiver.ReasoningPart); !ok {
		t.Error("parts lost their interleaved order")
	}
}
