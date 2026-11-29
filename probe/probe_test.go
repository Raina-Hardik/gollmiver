package probe_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/probe"
)

type fake struct {
	err   error
	reply gollmiver.Message
}

func (f fake) Name() string                         { return "fake" }
func (f fake) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }
func (f fake) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &gollmiver.Response{Message: f.reply}, nil
}
func (f fake) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	return func(yield func(gollmiver.Chunk, error) bool) {
		if f.err != nil {
			yield(gollmiver.Chunk{}, f.err)
			return
		}
		for _, s := range []string{"one", " two"} {
			if !yield(gollmiver.Chunk{Text: s}, nil) {
				return
			}
		}
		yield(gollmiver.Chunk{Response: &gollmiver.Response{}}, nil)
	}
}

func TestReachable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"ok", nil, nil},
		{"bad request still reachable", &gollmiver.Error{StatusCode: 400}, nil},
		{"auth", &gollmiver.Error{StatusCode: 401}, probe.ErrAuth},
		{"network", &gollmiver.Error{Err: &net.OpError{Op: "dial", Err: errors.New("refused")}}, probe.ErrUnreachable},
		{"timeout", &gollmiver.Error{Err: context.DeadlineExceeded}, probe.ErrUnreachable},
	} {
		err := probe.Reachable(context.Background(), fake{err: tc.err})
		if (tc.want == nil) != (err == nil) || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestBuiltin(t *testing.T) {
	p := fake{reply: gollmiver.Message{Parts: []gollmiver.Part{
		gollmiver.TextPart{Text: `{"capital":"Paris"}`},
		gollmiver.ToolCall{ID: "1", Name: "get_time", Arguments: `{"tz":"UTC"}`},
	}}}
	c := probe.Observed(probe.Run(context.Background(), p, probe.Builtin()...))
	want := gollmiver.Capabilities{Streaming: true, Tools: true, Seed: true, Vision: true, StructuredOutput: gollmiver.StructuredStrict}
	if c != want {
		t.Errorf("observed %+v, want %+v", c, want)
	}

	failing := fake{err: &gollmiver.Error{StatusCode: 400}}
	results := probe.Run(context.Background(), failing, probe.Builtin()...)
	if c := probe.Observed(results); c.Streaming || c.Tools || c.Vision {
		t.Errorf("failing provider observed %+v", c)
	}
	if results[0].Err == nil || results[0].Probe != "streaming" {
		t.Errorf("result = %+v", results[0])
	}
}
