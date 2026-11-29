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

## License

[Apache-2.0](LICENSE)
