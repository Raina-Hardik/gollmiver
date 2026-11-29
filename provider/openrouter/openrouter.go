// Package openrouter is the driver for OpenRouter, which routes one
// OpenAI-compatible API to many providers. Import it to register the
// "openrouter" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/openrouter"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "openrouter", Model: "openai/gpt-5.4-nano", APIKey: key})
//
// Model IDs are "vendor/model" and case-sensitive. OpenRouter's optional
// attribution headers go in Config.Options["headers"], e.g.
// {"HTTP-Referer": "https://example.com", "X-Title": "My app"}.
package openrouter

import (
	_ "embed"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// Name is the driver's registered name.
const Name = "openrouter"

// BaseURL is OpenRouter's API endpoint.
const BaseURL = "https://openrouter.ai/api/v1"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
}

// Dialect is OpenRouter's dialect of the compatible API.
var Dialect = openaicompat.Dialect{Driver: Name, BaseURL: BaseURL}

// New returns an OpenRouter provider.
func New(cfg gollmiver.Config) (*openaicompat.Provider, error) {
	return openaicompat.NewDialect(cfg, Dialect)
}
