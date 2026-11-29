# Design

Gollmiver is an omni-provider Go SDK: one API for many LLM providers.
It is a library, not a proxy. It does not cover everything yet. The long-term
goal is feature parity with Python's litellm.

## Slices

1. **Chat.** Providers in priority order: OpenAI-compatible (the base),
   OpenAI, Anthropic, Ollama, vLLM, OpenRouter, Gemini, Moonshot (Kimi).
2. **Beyond chat.** Embeddings, images, audio, rerank.
3. **Decisions.** Typed answers from a fixed set of options: OpenAI's
   Decisions API and Jev-compatible APIs (Jev, Laya, Clef).

Many quirks and compatibility details can be borrowed from litellm.

## Layout

| Path | What |
|---|---|
| `gollmiver` | Core types, `Provider`, registries, config, `Wrap` |
| `provider/openai`, `provider/anthropic`, `provider/openaicompat` | Drivers |
| `quirk` | Built-in quirks |
| `retry`, `probe` | Opt-in middleware and probes |
| `otel` | OpenTelemetry middleware (separate module) |
| `cmd/gollmiver` | CLI (separate module) |

The core module stays light. Heavy dependencies live in their own modules.

## Provider

```go
type Provider interface {
    Name() string
    Capabilities() Capabilities
    Complete(ctx context.Context, req Request) (*Response, error)
    Stream(ctx context.Context, req Request) iter.Seq2[Chunk, error]
}
```

All types are ours. No vendor SDK type appears in the public API.

## Registry

Drivers register themselves by name, like `database/sql`:

```go
import _ "github.com/agnisys/gollmiver/provider/openai"

p, err := gollmiver.New(gollmiver.Config{Driver: "openai", Model: "gpt-x"})
```

`Register(name, factory)` panics on duplicates. Every driver also exports
its own `New` for callers who avoid globals.

## Unset means not sent

Optional request fields are pointers. A nil field is not sent, so the
provider's own default applies. Gollmiver never injects a default value.

If a provider requires a field the caller left unset, the call fails with
`ErrMissingParam`. With fallback enabled, a quirk may fill it in and log a
warning. There are no per-provider exceptions.

## Capabilities and quirks

- **Capabilities and limits are data**: an embedded TOML matrix of driver
  and model defaults, which the user's config can override.
- **Quirks are code**: named rules in their own registry, such as
  `no-temperature` or `clamp-temperature`. The matrix refers to them by name,
  and quirks read limits from it.

```toml
[moonshot."kimi-*"]
max_temperature = 0.6
quirks = ["clamp-temperature"]
```

A quirk can:

- adjust a request before it is sent, or
- recover after the provider rejects one.

A change that alters what the caller asked for (dropping, clamping or filling
in a value) needs fallback enabled. With fallback on, the change is made and
logged as a warning. With it off, the call fails before anything is sent:
`ErrUnsupported`, or `ErrMissingParam` for a missing value.

Every change a quirk makes is recorded.

## What was sent

`Response.Wire` and errors both carry a report:

- the parameters actually sent,
- each quirk adjustment and why it was made,
- each transport attempt.

Callers never have to guess what reached the provider.

## Config and keys

Precedence: explicit value, then environment (e.g. `OPENAI_API_KEY`), then
`$XDG_CONFIG_HOME/gollmiver/config.toml`, then built-in defaults. Keys are
case-sensitive, because model IDs are.

## Middleware

```go
p = gollmiver.Wrap(p, retry.New(policy), otel.Trace())
```

Everything is opt-in. Retry honours `Retry-After` and has a configurable
policy. Warnings go to the caller's `slog.Logger`.

## Probes

Opt-in checks of what a provider actually supports. Gollmiver ships
built-in probes for reachability, streaming, tools, structured output, seed
and vision; you can write your own. Probes cost tokens, so they never run
automatically.

## Versions

- `@main`: newest commit
- `@latest`: newest stable release
- `@vX.Y.Z-alpha.N`: pinned prerelease

The first tag will be `v0.1.0-alpha.1`. Sub-modules are tagged with a
prefix, e.g. `otel/v0.1.0`.
