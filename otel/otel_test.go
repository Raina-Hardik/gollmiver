package otel_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agnisys/gollmiver"
	gotel "github.com/agnisys/gollmiver/otel"
)

type fake struct{ err error }

func (fake) Name() string                         { return "fake" }
func (fake) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }
func (f fake) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &gollmiver.Response{Model: "m-001", FinishReason: gollmiver.FinishStop,
		Usage: gollmiver.Usage{InputTokens: 10, OutputTokens: 5}, Wire: gollmiver.Wire{Attempts: []gollmiver.Attempt{{StatusCode: 200}}}}, nil
}
func (f fake) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	return func(yield func(gollmiver.Chunk, error) bool) {
		r, err := f.Complete(ctx, req)
		if err != nil {
			yield(gollmiver.Chunk{}, err)
			return
		}
		if yield(gollmiver.Chunk{Text: "hi"}, nil) {
			yield(gollmiver.Chunk{Response: r}, nil)
		}
	}
}

func setup(f fake) (gollmiver.Provider, *tracetest.SpanRecorder, *sdkmetric.ManualReader) {
	sr := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	p := gollmiver.Wrap(f, gotel.Middleware(
		gotel.WithTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))),
		gotel.WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))),
		gotel.WithProviderName("openai"),
	))
	return p, sr, reader
}

func attrs(kv []attribute.KeyValue) map[string]attribute.Value {
	m := map[string]attribute.Value{}
	for _, a := range kv {
		m[string(a.Key)] = a.Value
	}
	return m
}

func TestCompleteSpanAndMetrics(t *testing.T) {
	p, sr, reader := setup(fake{})
	if _, err := p.Complete(context.Background(), gollmiver.Request{Model: "m", Temperature: new(0.2)}); err != nil {
		t.Fatal(err)
	}
	spans := sr.Ended()
	if len(spans) != 1 || spans[0].Name() != "chat m" {
		t.Fatalf("spans = %v", spans)
	}
	a := attrs(spans[0].Attributes())
	if a["gen_ai.provider.name"].AsString() != "openai" || a["gen_ai.request.temperature"].AsFloat64() != 0.2 ||
		a["gen_ai.usage.input_tokens"].AsInt64() != 10 || a["gen_ai.response.model"].AsString() != "m-001" {
		t.Errorf("attributes = %v", a)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names[m.Name] = true
		}
	}
	if !names["gen_ai.client.token.usage"] || !names["gen_ai.client.operation.duration"] {
		t.Errorf("metrics = %v", names)
	}
}

func TestErrorSpan(t *testing.T) {
	p, sr, _ := setup(fake{err: &gollmiver.Error{StatusCode: 429}})
	if _, err := p.Complete(context.Background(), gollmiver.Request{Model: "m"}); err == nil {
		t.Fatal("want error")
	}
	s := sr.Ended()[0]
	if s.Status().Code != codes.Error || attrs(s.Attributes())["error.type"].AsString() != "rate_limit" {
		t.Errorf("status %v, attrs %v", s.Status(), s.Attributes())
	}
}

func TestStreamSpan(t *testing.T) {
	p, sr, _ := setup(fake{})
	if _, err := gollmiver.Collect(p.Stream(context.Background(), gollmiver.Request{Model: "m"})); err != nil {
		t.Fatal(err)
	}
	s := sr.Ended()
	if len(s) != 1 || len(s[0].Events()) != 1 || attrs(s[0].Attributes())["gen_ai.usage.output_tokens"].AsInt64() != 5 {
		t.Errorf("stream span = %+v", s)
	}
}
