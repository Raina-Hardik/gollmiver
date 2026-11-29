// Package openai is the driver for OpenAI's Chat Completions API. Import it
// to register the "openai" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/openai"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "openai", Model: "gpt-5.4-mini", APIKey: key})
//
// It is the OpenAI-compatible driver with OpenAI's defaults: it sends
// max_completion_tokens, and its matrix knows which model families reject
// which parameters.
package openai

import (
	_ "embed"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// Name is the driver's registered name.
const Name = "openai"

// BaseURL is OpenAI's API endpoint.
const BaseURL = "https://api.openai.com/v1"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
	gollmiver.RegisterEmbedder(Name, func(cfg gollmiver.Config) (gollmiver.Embedder, error) {
		return openaicompat.NewEmbedder(cfg, Dialect)
	})
	gollmiver.RegisterImageGenerator(Name, func(cfg gollmiver.Config) (gollmiver.ImageGenerator, error) {
		return openaicompat.NewImageGenerator(cfg, Dialect)
	})
	gollmiver.RegisterDecider(Name, func(cfg gollmiver.Config) (gollmiver.Decider, error) {
		return NewDecider(cfg)
	})
	gollmiver.RegisterSpeaker(Name, func(cfg gollmiver.Config) (gollmiver.Speaker, error) {
		return openaicompat.NewAudio(cfg, Dialect)
	})
	gollmiver.RegisterTranscriber(Name, func(cfg gollmiver.Config) (gollmiver.Transcriber, error) {
		return openaicompat.NewAudio(cfg, Dialect)
	})
}

// Dialect is OpenAI's dialect of the compatible API.
var Dialect = openaicompat.Dialect{
	Driver:         Name,
	BaseURL:        BaseURL,
	MaxTokensField: "max_completion_tokens",
}

// New returns an OpenAI provider.
func New(cfg gollmiver.Config) (*openaicompat.Provider, error) {
	return openaicompat.NewDialect(cfg, Dialect)
}
