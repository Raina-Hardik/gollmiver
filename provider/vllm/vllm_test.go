package vllm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	_ "github.com/agnisys/gollmiver/provider/vllm"
)

// No live server is recorded; the reply is the compat driver's fixture in
// the OpenAI format these servers speak.
func TestDefaultEndpoint(t *testing.T) {
	c := conformance.NewCapture(t, "../openaicompat/testdata/complete.json")
	p, err := gollmiver.New(gollmiver.Config{Driver: "vllm", Model: "some/Model", HTTPClient: c.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Complete(context.Background(), gollmiver.Request{Messages: []gollmiver.Message{gollmiver.User("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Request.URL.String(); got != "http://localhost:8000/v1/chat/completions" {
		t.Errorf("URL = %s", got)
	}
	if c.Request.Header.Get("Authorization") != "" {
		t.Error("no key configured, but an Authorization header was sent")
	}
	if r.Text() == "" {
		t.Error("no reply text")
	}
}

func TestRerank(t *testing.T) {
	c := conformance.NewCapture(t, "testdata/rerank.json")
	r, err := gollmiver.NewReranker(gollmiver.Config{Driver: "vllm", Model: "BAAI/bge-reranker-v2-m3", HTTPClient: c.Client()})
	if err != nil {
		t.Fatal(err)
	}
	docs := []string{"Bananas are yellow.", "Paris is the capital of France.", "France is in Europe."}
	out, err := r.Rerank(context.Background(), gollmiver.RerankRequest{Query: "capital of France", Documents: docs, TopN: new(3)})
	if err != nil {
		t.Fatal(err)
	}
	if c.Request.URL.String() != "http://localhost:8000/v1/rerank" || !strings.Contains(string(c.Body), `"top_n":3`) {
		t.Errorf("request %s %s", c.Request.URL, c.Body)
	}
	if len(out.Results) != 3 || out.Results[0].Index != 1 || out.Results[1].Index != 2 || out.Usage.TotalTokens != 42 {
		t.Errorf("results = %+v", out)
	}
}
