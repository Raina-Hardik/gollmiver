// Package otel is opt-in OpenTelemetry instrumentation for gollmiver
// providers. It is a separate module, so OpenTelemetry's dependencies reach
// only programs that use it.
//
//	p = gollmiver.Wrap(p, otel.Middleware())
//
// Each Complete or Stream call becomes a span named "chat <model>" with the
// OpenTelemetry GenAI semantic convention attributes, and records the
// gen_ai.client.token.usage and gen_ai.client.operation.duration metrics.
// Message content is never recorded.
package otel

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/agnisys/gollmiver"
)

const scope = "github.com/agnisys/gollmiver/otel"

// Option configures the middleware.
type Option func(*options)

type options struct {
	tp       trace.TracerProvider
	mp       metric.MeterProvider
	provider string
}

// WithTracerProvider sets the tracer provider. Default: the global one.
func WithTracerProvider(tp trace.TracerProvider) Option { return func(o *options) { o.tp = tp } }

// WithMeterProvider sets the meter provider. Default: the global one.
func WithMeterProvider(mp metric.MeterProvider) Option { return func(o *options) { o.mp = mp } }

// WithProviderName sets gen_ai.provider.name, e.g. "openai". Default: the
// provider's Name().
func WithProviderName(name string) Option { return func(o *options) { o.provider = name } }

// Middleware traces and measures every call.
func Middleware(opts ...Option) gollmiver.Middleware {
	o := options{tp: otel.GetTracerProvider(), mp: otel.GetMeterProvider()}
	for _, opt := range opts {
		opt(&o)
	}
	meter := o.mp.Meter(scope)
	tokens, _ := meter.Int64Histogram("gen_ai.client.token.usage",
		metric.WithUnit("{token}"), metric.WithDescription("Tokens used per call"))
	duration, _ := meter.Float64Histogram("gen_ai.client.operation.duration",
		metric.WithUnit("s"), metric.WithDescription("Call duration"))
	return func(next gollmiver.Provider) gollmiver.Provider {
		return &provider{Provider: next, o: o, tracer: o.tp.Tracer(scope), tokens: tokens, duration: duration}
	}
}

type provider struct {
	gollmiver.Provider
	o        options
	tracer   trace.Tracer
	tokens   metric.Int64Histogram
	duration metric.Float64Histogram
}

func (p *provider) providerName() string {
	if p.o.provider != "" {
		return p.o.provider
	}
	return p.Name()
}

func (p *provider) start(ctx context.Context, req gollmiver.Request, stream bool) (context.Context, trace.Span, []attribute.KeyValue) {
	model := req.Model
	if model == "" {
		model = "unknown"
	}
	base := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.provider.name", p.providerName()),
		attribute.String("gen_ai.request.model", model),
	}
	attrs := append([]attribute.KeyValue(nil), base...)
	if req.Temperature != nil {
		attrs = append(attrs, attribute.Float64("gen_ai.request.temperature", *req.Temperature))
	}
	if req.TopP != nil {
		attrs = append(attrs, attribute.Float64("gen_ai.request.top_p", *req.TopP))
	}
	if req.MaxTokens != nil {
		attrs = append(attrs, attribute.Int("gen_ai.request.max_tokens", *req.MaxTokens))
	}
	if req.Seed != nil {
		attrs = append(attrs, attribute.Int64("gen_ai.request.seed", *req.Seed))
	}
	attrs = append(attrs, attribute.Bool("gollmiver.stream", stream))
	ctx, span := p.tracer.Start(ctx, "chat "+model, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	return ctx, span, base
}

func (p *provider) end(ctx context.Context, span trace.Span, base []attribute.KeyValue, began time.Time, r *gollmiver.Response, err error) {
	attrs := base
	if err != nil {
		class := "unknown"
		var e *gollmiver.Error
		if errors.As(err, &e) {
			class = string(e.Class())
			span.SetAttributes(attribute.Int("gollmiver.attempts", len(e.Wire.Attempts)))
		}
		attrs = append(attrs, attribute.String("error.type", class))
		span.SetAttributes(attribute.String("error.type", class))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	if r != nil {
		span.SetAttributes(
			attribute.String("gen_ai.response.model", r.Model),
			attribute.StringSlice("gen_ai.response.finish_reasons", []string{string(r.FinishReason)}),
			attribute.Int("gen_ai.usage.input_tokens", r.Usage.InputTokens),
			attribute.Int("gen_ai.usage.output_tokens", r.Usage.OutputTokens),
			attribute.Int("gollmiver.attempts", len(r.Wire.Attempts)),
		)
		in := metric.WithAttributes(append(attrs, attribute.String("gen_ai.token.type", "input"))...)
		out := metric.WithAttributes(append(attrs, attribute.String("gen_ai.token.type", "output"))...)
		p.tokens.Record(ctx, int64(r.Usage.InputTokens), in)
		p.tokens.Record(ctx, int64(r.Usage.OutputTokens), out)
	}
	p.duration.Record(ctx, time.Since(began).Seconds(), metric.WithAttributes(attrs...))
	span.End()
}

func (p *provider) Complete(ctx context.Context, req gollmiver.Request) (*gollmiver.Response, error) {
	began := time.Now()
	ctx, span, base := p.start(ctx, req, false)
	r, err := p.Provider.Complete(ctx, req)
	p.end(ctx, span, base, began, r, err)
	return r, err
}

func (p *provider) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	return gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		began := time.Now()
		ctx, span, base := p.start(ctx, req, true)
		var final *gollmiver.Response
		var failed error
		defer func() { p.end(ctx, span, base, began, final, failed) }()
		first := true
		for c, err := range p.Provider.Stream(ctx, req) {
			if first && err == nil {
				span.AddEvent("gen_ai.first_chunk")
				first = false
			}
			if err != nil {
				failed = err
			}
			if c.Response != nil {
				final = c.Response
			}
			if !yield(c, err) {
				return
			}
		}
	})
}
