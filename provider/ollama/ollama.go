// Package ollama is the driver for Ollama's OpenAI-compatible API. Import it
// to register the "ollama" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/ollama"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "ollama", Model: "llama3.3"})
//
// It talks to http://localhost:11434/v1 unless Config.BaseURL says
// otherwise, and needs no API key.
package ollama

import (
	_ "embed"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// Name is the driver's registered name.
const Name = "ollama"

// BaseURL is Ollama's default local endpoint.
const BaseURL = "http://localhost:11434/v1"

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
}

// Dialect is Ollama's dialect of the compatible API.
var Dialect = openaicompat.Dialect{Driver: Name, BaseURL: BaseURL, ThinkTags: true}

// New returns an Ollama provider.
func New(cfg gollmiver.Config) (*openaicompat.Provider, error) {
	return openaicompat.NewDialect(cfg, Dialect)
}
