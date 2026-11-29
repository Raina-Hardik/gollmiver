// Package moonshot is the driver for Moonshot AI's Kimi models, which speak
// an OpenAI-compatible API. Import it to register the "moonshot" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/moonshot"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "moonshot", Model: "kimi-k2.6", APIKey: key})
//
// Kimi thinking models return reasoning_content and expect it back on later
// turns, so this driver sends it.
package moonshot

import (
	_ "embed"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// Name is the driver's registered name.
const Name = "moonshot"

// BaseURL is Moonshot's international endpoint. Use Config.BaseURL for
// https://api.moonshot.cn/v1.
const BaseURL = "https://api.moonshot.ai/v1"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
}

// Dialect is Moonshot's dialect of the compatible API.
var Dialect = openaicompat.Dialect{
	Driver:        Name,
	BaseURL:       BaseURL,
	SendReasoning: true,
}

// New returns a Moonshot provider.
func New(cfg gollmiver.Config) (*openaicompat.Provider, error) {
	return openaicompat.NewDialect(cfg, Dialect)
}
