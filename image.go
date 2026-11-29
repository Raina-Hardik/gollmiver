package gollmiver

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
)

// ImageGenerator makes images from a prompt. Drivers implement it; get one
// with NewImageGenerator or a driver's own constructor.
type ImageGenerator interface {
	// Name is the instance name from Config.Name.
	Name() string

	// GenerateImage returns the generated images. On failure the error is
	// an *Error carrying the Wire report.
	GenerateImage(ctx context.Context, req ImageRequest) (*ImageResponse, error)
}

// ImageRequest asks for images. Optional fields are sent only when set.
type ImageRequest struct {
	// Model overrides Config.Model when set.
	Model  string
	Prompt string

	// N is how many images to make.
	N *int

	// Size, e.g. "1024x1024". Allowed values depend on the model.
	Size string

	// Quality, e.g. "low", "high". Allowed values depend on the model.
	Quality string

	// Format is the image format to return, e.g. "png", "jpeg", "webp".
	Format string

	// Extra holds provider-specific body fields, merged in last.
	Extra map[string]any
}

// ImageResponse holds generated images.
type ImageResponse struct {
	Images []GeneratedImage
	Model  string
	Usage  Usage
	Wire   Wire
}

// GeneratedImage is one image, as bytes or as a URL, depending on the
// provider.
type GeneratedImage struct {
	Data      []byte
	MediaType string
	URL       string

	// RevisedPrompt is the prompt the provider actually used, if it
	// rewrote yours.
	RevisedPrompt string
}

// ImageGeneratorFactory builds an ImageGenerator from a Config.
type ImageGeneratorFactory func(Config) (ImageGenerator, error)

var imageGenerators = newRegistry[ImageGeneratorFactory]("image generator")

// RegisterImageGenerator makes an image driver available to
// NewImageGenerator. It panics if name is empty, f is nil, or name is taken.
func RegisterImageGenerator(name string, f ImageGeneratorFactory) {
	if f == nil {
		panic("gollmiver: RegisterImageGenerator " + name + " with nil factory")
	}
	imageGenerators.register(name, f)
}

// NewImageGenerator builds an ImageGenerator with the driver named in
// cfg.Driver.
func NewImageGenerator(cfg Config) (ImageGenerator, error) {
	f, err := lookup(imageGenerators, &cfg, "image generation")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// ImageGenerators returns the registered image driver names, sorted.
func ImageGenerators() []string { return imageGenerators.names() }

// lookup finds a driver's factory and fills Config defaults.
func lookup[T any](r *registry[T], cfg *Config, what string) (T, error) {
	var zero T
	if cfg.Driver == "" {
		return zero, fmt.Errorf("gollmiver: Config.Driver is required")
	}
	f, ok := r.get(cfg.Driver)
	if !ok {
		return zero, fmt.Errorf("%w %q for %s (forgot to import it, or it has none?)", ErrUnknownDriver, cfg.Driver, what)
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
	return f, nil
}
