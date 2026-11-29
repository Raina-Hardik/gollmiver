# gollmiver

Gollmiver (say "Gulliver") is a Go library for talking to LLM providers.

gollmiver formats requests for OpenAI, Anthropic and OpenAI-compatible
endpoints and reads their replies behind one interface. Provider quirks
live here, so your code doesn't have to know about them.

> **Status:** early. The API is not stable yet.

## Install

```sh
go get github.com/agnisys/gollmiver
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Use

```go
import (
	"github.com/agnisys/gollmiver"
	_ "github.com/agnisys/gollmiver/provider/anthropic"
)

p, err := gollmiver.New(gollmiver.Config{
	Driver: "anthropic",
	Model:  "claude-haiku-5-5",
	APIKey: os.Getenv("ANTHROPIC_API_KEY"),
})
r, err := p.Complete(ctx, gollmiver.Request{
	Messages:  []gollmiver.Message{gollmiver.User("Hello!")},
	MaxTokens: new(1024),
})
fmt.Println(r.Text())
```

`p.Stream` returns an iterator of chunks. Unset fields are never sent, and
`r.Wire` reports exactly what was.

| Driver | Package | Chat | Embed | Image | Audio | Rerank | Decide |
|---|---|---|---|---|---|---|---|
| OpenAI-compatible (any server) | `provider/openaicompat` | ✓ | ✓ | ✓ | ✓ | ✓ | |
| OpenAI | `provider/openai` | ✓ | ✓ | ✓ | ✓ | | ✓ |
| Anthropic | `provider/anthropic` | ✓ | | | | | |
| Gemini | `provider/gemini` | ✓ | ✓ | | | | |
| Moonshot (Kimi) | `provider/moonshot` | ✓ | | | | | |
| OpenRouter | `provider/openrouter` | ✓ | | | | | |
| Ollama | `provider/ollama` | ✓ | ✓ | | | | |
| vLLM | `provider/vllm` | ✓ | ✓ | | | ✓ | |
| System One (Jev, Laya, Clef) | `provider/systemone` | | | | | | ✓ |

Each column is its own interface: `Provider`, `Embedder`, `ImageGenerator`,
`Speaker` and `Transcriber`, `Reranker`, `Decider`.

Opt-in extras: `retry` (backoff middleware), `probe` (check what a provider
really supports), `config` (named providers from `$XDG_CONFIG_HOME`). Two
separate modules keep their dependencies out of the library: `otel`
(OpenTelemetry tracing and metrics) and `cmd/gollmiver`, a CLI for chatting
with, pinging and probing providers.

See [docs/design.md](docs/design.md) for how it fits together.

## License

[Apache-2.0](LICENSE)
