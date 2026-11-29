# Contributing

Thanks for helping out. Bug reports, fixes and new providers are all welcome.

## Before you start

For anything bigger than a small fix, especially a new provider, open an
issue first so we can agree on the approach.

## Setup

You need Go 1.27 or newer.

    go test ./...

CI also runs `gofmt`, `go vet` and `golangci-lint`. If you use
[mise](https://mise.jdx.dev), `mise install` gets the same tools and
`mise run check` runs everything CI does.

## Adding or fixing a provider

Include tests that use recorded request and reply fixtures. CI has no API
keys, so tests must not call real endpoints.

## Reporting a provider change

Providers change their APIs without warning. If a call that used to work now
fails, open an issue with:

- the provider and model
- the error or unexpected reply
- roughly when it started

## Pull requests

- One change per PR, with tests.
- PR titles follow `verb(scope): desc`, e.g.
  `fix(anthropic): handle empty stop reason`.
- Keep the description short: what changed and why.

## AI-assisted contributions

You're welcome to use AI tools. If you do:

- add a `Co-authored-by` trailer to your commits,
- tick the box in the PR template,
- end the PR title with `[AI]`, e.g.
  `fix(anthropic): handle empty stop reason [AI]`.

You are responsible for every line you submit: understand it, test it, and
be ready to explain it.

## Code of conduct

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md).

## License

By contributing, you agree that your work is licensed under
[Apache-2.0](LICENSE).
