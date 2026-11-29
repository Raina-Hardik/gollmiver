package gollmiver

import "context"

// Reranker orders documents by relevance to a query. Drivers implement it;
// get one with NewReranker or a driver's own constructor.
type Reranker interface {
	Name() string

	// Rerank scores documents against the query. On failure the error is
	// an *Error carrying the Wire report.
	Rerank(ctx context.Context, req RerankRequest) (*RerankResponse, error)
}

// RerankRequest asks for a ranking. Optional fields are sent only when set.
type RerankRequest struct {
	// Model overrides Config.Model when set.
	Model     string
	Query     string
	Documents []string

	// TopN limits the results to the best N.
	TopN *int

	// Extra holds provider-specific body fields, merged in last.
	Extra map[string]any
}

// RerankResponse holds results, most relevant first.
type RerankResponse struct {
	Results []RerankResult
	Model   string
	Usage   Usage
	Wire    Wire
}

// RerankResult is one document's score. Index points into
// RerankRequest.Documents.
type RerankResult struct {
	Index int
	Score float64
}

// RerankerFactory builds a Reranker from a Config.
type RerankerFactory func(Config) (Reranker, error)

var rerankers = newRegistry[RerankerFactory]("reranker")

// RegisterReranker makes a rerank driver available to NewReranker.
func RegisterReranker(name string, f RerankerFactory) {
	if f == nil {
		panic("gollmiver: RegisterReranker " + name + " with nil factory")
	}
	rerankers.register(name, f)
}

// NewReranker builds a Reranker with the driver named in cfg.Driver.
func NewReranker(cfg Config) (Reranker, error) {
	f, err := lookup(rerankers, &cfg, "rerank")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// Rerankers returns the registered rerank driver names, sorted.
func Rerankers() []string { return rerankers.names() }
