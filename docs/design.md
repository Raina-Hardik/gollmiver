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

A message is a list of parts: text, images, reasoning and tool calls, in
the order the provider returned them. Some providers reject a history whose
order or signatures changed, so a reply can be appended to the next request
as is. Opaque provider data (reasoning signatures, Gemini's signatures on
tool calls) rides along on the parts.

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
[openai."gpt-6*"]
reasoning = true
fixed_temperature = 1.0            # the one temperature it accepts
reasoning_efforts = ["low", "medium", "high", "xhigh", "max"]
quirks = ["no-temperature", "no-top-p", "no-stop"]
```

Besides capabilities, the matrix holds limits and behaviour: maximum
output tokens and temperature, a fixed temperature, the accepted reasoning
efforts and default effort, and the model's reasoning style (named levels
or a token budget).

A quirk can:

- adjust a request before it is sent, or
- recover after the provider rejects one.

A change that alters what the caller asked for (dropping, clamping or filling
in a value) needs fallback enabled. With fallback on, the change is made and
logged as a warning. With it off, the call fails before anything is sent:
`ErrUnsupported`, or `ErrMissingParam` for a missing value.

Every change a quirk makes is recorded.

To key a stored reply on how a model is sent, use `gollmiver.Profile(driver,
model)`. It returns `driver/N:hash`. `N` is the driver's encoder version,
bumped by hand when its encoder changes what it sends. `hash` covers the
resolved `ModelSpec`, so a `defaults.toml` edit moves it without a bump.

## What was sent

`Response.Wire` and errors both carry a report:

- the parameters actually sent,
- each quirk adjustment and why it was made,
- each transport attempt.

Callers never have to guess what reached the provider.

To see the request before the reply arrives, set `Config.OnSend`. It gets a
`SendEvent` just before each HTTP attempt, retries and quirk recoveries
included: the attempt number and a copy of the exact body bytes. A retry
middleware continues the numbering with `WithAttemptBase`.

## Config and keys

The `config` package reads named providers from
`$XDG_CONFIG_HOME/gollmiver/config.toml`, and model overrides from a
`matrix.toml` beside it. Keys are case-sensitive, because model IDs are.

API keys never live in the file. A key comes from an explicit value, or
else the first environment variable set among the provider's `api_key_env`,
`<NAME>_API_KEY` and `<DRIVER>_API_KEY`.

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
