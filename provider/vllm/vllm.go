// Package vllm is the driver for vLLM's OpenAI-compatible server. Import it
// to register the "vllm" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/vllm"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "vllm", BaseURL: "http://gpu-box:8000/v1", Model: "Qwen/Qwen3-32B"})
//
// It talks to http://localhost:8000/v1 unless Config.BaseURL says
// otherwise. Set Config.APIKey if the server was started with --api-key.
package vllm

import (
	_ "embed"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/provider/openaicompat"
)

// Name is the driver's registered name.
const Name = "vllm"

// BaseURL is vLLM's default local endpoint.
const BaseURL = "http://localhost:8000/v1"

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
	gollmiver.RegisterReranker(Name, func(cfg gollmiver.Config) (gollmiver.Reranker, error) {
		return openaicompat.NewReranker(cfg, Dialect)
	})
}

// Dialect is vLLM's dialect of the compatible API.
var Dialect = openaicompat.Dialect{Driver: Name, BaseURL: BaseURL, ThinkTags: true}

// New returns a vLLM provider.
func New(cfg gollmiver.Config) (*openaicompat.Provider, error) {
	return openaicompat.NewDialect(cfg, Dialect)
}
