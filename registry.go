package gollmiver

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
)

// Config configures one provider instance.
type Config struct {
	// Driver is the registered driver name, e.g. "openai". Required.
	Driver string

	// Name labels this instance. It defaults to Driver.
	Name string

	// BaseURL overrides the driver's default endpoint.
	BaseURL string

	// Model is used when Request.Model is empty.
	Model string

	APIKey string

	// HTTPClient defaults to http.DefaultClient.
	HTTPClient *http.Client

	// Fallback lets quirks recover from a rejected request, or fill in a
	// required field the caller left unset. Each recovery logs a warning.
	Fallback bool

	// Matrix overrides the driver's built-in model specs. See Matrix.
	Matrix *Matrix

	// Logger receives warnings. It defaults to slog.Default(). Use a
	// logger with a discarding handler to silence them.
	Logger *slog.Logger

	// OnSend is called before each HTTP attempt of a chat call, retries
	// and quirk recoveries included, with the exact request body. It runs
	// on the calling goroutine before the request is sent, so a slow
	// callback delays the call. It is not called when nothing is sent,
	// e.g. for a missing model or an unsupported parameter. Nil does
	// nothing.
	OnSend func(SendEvent)

	// Options holds driver-specific settings.
	Options map[string]any
}

// Factory builds a Provider from a Config.
type Factory func(Config) (Provider, error)

var providers = newRegistry[Factory]("driver")

// Register makes a driver available to New under name. Drivers call it from
// init. It panics if name is empty, f is nil, or name is already taken.
func Register(name string, f Factory) {
	if f == nil {
		panic("gollmiver: Register driver " + name + " with nil factory")
	}
	providers.register(name, f)
}

// New builds a Provider with the driver named in cfg.Driver. Import the
// driver's package first, e.g.
//
//	import _ "github.com/agnisys/gollmiver/provider/openai"
func New(cfg Config) (Provider, error) {
	if cfg.Driver == "" {
		return nil, fmt.Errorf("gollmiver: Config.Driver is required")
	}
	f, ok := providers.get(cfg.Driver)
	if !ok {
		return nil, fmt.Errorf("%w %q (forgot to import it?)", ErrUnknownDriver, cfg.Driver)
	}
	if cfg.Name == "" {
		cfg.Name = cfg.Driver
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = http.DefaultClient
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return f(cfg)
}

// Drivers returns the registered driver names, sorted.
func Drivers() []string { return providers.names() }

// registry maps names to values. Chat drivers use it now; embedders,
// deciders and quirks will reuse it.
type registry[T any] struct {
	kind string
	mu   sync.RWMutex
	m    map[string]T
}

func newRegistry[T any](kind string) *registry[T] {
	return &registry[T]{kind: kind, m: map[string]T{}}
}

func (r *registry[T]) register(name string, v T) {
	if name == "" {
		panic("gollmiver: register " + r.kind + " with empty name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.m[name]; dup {
		panic("gollmiver: " + r.kind + " " + name + " registered twice")
	}
	r.m[name] = v
}

func (r *registry[T]) get(name string) (T, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.m[name]
	return v, ok
}

func (r *registry[T]) names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.m))
	for n := range r.m {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}
