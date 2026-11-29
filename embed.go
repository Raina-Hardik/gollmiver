package gollmiver

import "context"

// Embedder turns text into vectors. Drivers implement it; get one with
// NewEmbedder or a driver's own constructor.
type Embedder interface {
	// Name is the instance name from Config.Name.
	Name() string

	// Embed returns one vector per input, in order. On failure the error is
	// an *Error carrying the Wire report.
	Embed(ctx context.Context, req EmbedRequest) (*EmbedResponse, error)
}

// EmbedRequest asks for embeddings.
type EmbedRequest struct {
	// Model overrides Config.Model when set.
	Model string

	Inputs []string

	// Dimensions asks for shorter vectors, where the model supports it.
	Dimensions *int

	// Extra holds provider-specific body fields, merged in last.
	Extra map[string]any
}

// EmbedResponse holds embeddings.
type EmbedResponse struct {
	// Vectors has one embedding per input, in input order.
	Vectors [][]float32

	Model string
	Usage Usage
	Wire  Wire
}

// EmbedderFactory builds an Embedder from a Config.
type EmbedderFactory func(Config) (Embedder, error)

var embedders = newRegistry[EmbedderFactory]("embedder")

// RegisterEmbedder makes an embedding driver available to NewEmbedder. It
// panics if name is empty, f is nil, or name is already taken.
func RegisterEmbedder(name string, f EmbedderFactory) {
	if f == nil {
		panic("gollmiver: RegisterEmbedder " + name + " with nil factory")
	}
	embedders.register(name, f)
}

// NewEmbedder builds an Embedder with the driver named in cfg.Driver.
func NewEmbedder(cfg Config) (Embedder, error) {
	f, err := lookup(embedders, &cfg, "embeddings")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// Embedders returns the registered embedding driver names, sorted.
func Embedders() []string { return embedders.names() }
