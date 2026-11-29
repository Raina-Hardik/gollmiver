package ollama_test

import (
	"context"
	"errors"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	_ "github.com/agnisys/gollmiver/provider/ollama"
)

// No live server is recorded; the reply is the compat driver's fixture in
// the OpenAI format these servers speak.
func TestDefaultEndpoint(t *testing.T) {
	c := conformance.NewCapture(t, "../openaicompat/testdata/complete.json")
	p, err := gollmiver.New(gollmiver.Config{Driver: "ollama", Model: "some/Model", HTTPClient: c.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Complete(context.Background(), gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Request.URL.String(); got != "http://localhost:11434/v1/chat/completions" {
		t.Errorf("URL = %s", got)
	}
	if c.Request.Header.Get("Authorization") != "" {
		t.Error("no key configured, but an Authorization header was sent")
	}
	if r.Text() == "" {
		t.Error("no reply text")
	}
}

func TestToolChoiceRefused(t *testing.T) {
	c := conformance.NewCapture(t, "../openaicompat/testdata/complete.json")
	p, _ := gollmiver.New(gollmiver.Config{Driver: "ollama", Model: "m", HTTPClient: c.Client()})
	req := gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}, Tools: []gollmiver.Tool{{Name: "f"}},
		ToolChoice: &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceRequired}}
	if _, err := p.Complete(context.Background(), req); !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}
