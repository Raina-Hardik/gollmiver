package gollmiver

import "context"

// Provider talks to one LLM provider.
//
// Drivers implement it. Get one with New, or with a driver's own constructor.
type Provider interface {
	// Name is the instance name from Config.Name.
	Name() string

	// Capabilities reports what this provider and model support.
	Capabilities() Capabilities

	// Complete sends a request and waits for the whole reply.
	// On failure the error is an *Error carrying the Wire report.
	Complete(ctx context.Context, req Request) (*Response, error)

	// Stream sends a request and yields the reply as it arrives.
	// See Stream for its rules.
	Stream(ctx context.Context, req Request) Stream
}

// Capabilities says what a provider and model support.
type Capabilities struct {
	Streaming        bool
	Tools            bool
	Vision           bool
	Seed             bool
	Reasoning        bool
	StructuredOutput StructuredOutput
}

// StructuredOutput is the level of JSON output support.
type StructuredOutput string

const (
	StructuredNone   StructuredOutput = "none"   // no JSON mode
	StructuredJSON   StructuredOutput = "json"   // any JSON object
	StructuredSchema StructuredOutput = "schema" // takes a schema, may not enforce it
	StructuredStrict StructuredOutput = "strict" // enforces the schema
)

// Middleware wraps a Provider, e.g. to add retries or tracing.
type Middleware func(Provider) Provider

// Wrap applies middleware to p. The first middleware listed is the
// outermost, so it sees each call first.
func Wrap(p Provider, mw ...Middleware) Provider {
	for i := len(mw) - 1; i >= 0; i-- {
		p = mw[i](p)
	}
	return p
}
