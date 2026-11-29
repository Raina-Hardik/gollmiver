// Package openaicompat is the driver for OpenAI-compatible chat APIs
// (POST {base}/chat/completions). Import it to register the
// "openai-compatible" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/openaicompat"
//
//	p, err := gollmiver.New(gollmiver.Config{
//		Driver:  "openai-compatible",
//		BaseURL: "http://localhost:8000/v1",
//		Model:   "my-model",
//	})
//
// Other drivers for OpenAI-compatible providers build on it with NewDialect.
package openaicompat

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
	"github.com/agnisys/gollmiver/internal/toolname"
	_ "github.com/agnisys/gollmiver/quirk"
)

// Name is the driver's registered name.
const Name = "openai-compatible"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
}

// Dialect describes how one OpenAI-compatible provider differs from the
// plain API.
type Dialect struct {
	// Driver is the registered driver name. It selects the matrix entries
	// and marks the reasoning parts this provider produces.
	Driver string

	// BaseURL is used when Config.BaseURL is empty.
	BaseURL string

	// SendReasoning sends reasoning back as reasoning_content on assistant
	// messages, for providers that require it.
	SendReasoning bool

	// MaxTokensField is the body field for Request.MaxTokens. It defaults
	// to "max_tokens".
	MaxTokensField string

	// Headers are sent on every request. Config.Options["headers"]
	// (a map[string]string) adds to or overrides them.
	Headers map[string]string

	// ThinkTags splits <think>...</think> at the start of a reply out of the
	// text and into reasoning, for servers that leave it inline.
	ThinkTags bool

	// NoStreamUsage leaves out stream_options.include_usage, for servers
	// that reject it.
	NoStreamUsage bool
}

// Provider is an OpenAI-compatible provider.
type Provider struct {
	cfg     gollmiver.Config
	dialect Dialect
	kit     *driverkit.Kit
}

// New returns a provider for a plain OpenAI-compatible API.
// Config.BaseURL is required.
func New(cfg gollmiver.Config) (*Provider, error) {
	return NewDialect(cfg, Dialect{Driver: Name})
}

// NewDialect returns a provider for an OpenAI-compatible API with the
// given dialect.
func NewDialect(cfg gollmiver.Config, d Dialect) (*Provider, error) {
	cfg.Name = cmp.Or(cfg.Name, d.Driver)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, d.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	if _, err := gollmiver.Spec(d.Driver, cfg.Model, cfg.Matrix); err != nil {
		return nil, err
	}
	headers := maps.Clone(d.Headers)
	if extra, ok := cfg.Options["headers"].(map[string]string); ok {
		if headers == nil {
			headers = map[string]string{}
		}
		maps.Copy(headers, extra)
	}
	p := &Provider{cfg: cfg, dialect: d}
	p.kit = &driverkit.Kit{
		Driver: d.Driver,
		Config: cfg,
		Bulky:  []string{"messages", "tools"},
		Encode: func(req gollmiver.Request, _ gollmiver.ModelSpec, stream bool) (map[string]any, error) {
			return p.encode(req, stream)
		},
		NewRequest: func(ctx context.Context, body []byte, stream bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/chat/completions", body, stream)
			if err != nil {
				return nil, err
			}
			for k, v := range headers {
				hr.Header.Set(k, v)
			}
			if cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, nil
		},
		ParseError: func(body []byte) (string, string) {
			var eb errorBody
			if json.Unmarshal(body, &eb) != nil || eb.Error == nil {
				return "", ""
			}
			return eb.Error.code(), eb.Error.Message
		},
	}
	return p, nil
}

// Name returns Config.Name.
func (p *Provider) Name() string { return p.cfg.Name }

// Capabilities reports the matrix capabilities of Config.Model.
func (p *Provider) Capabilities() gollmiver.Capabilities {
	s, _ := p.kit.Spec(p.cfg.Model)
	return s.Capabilities
}

// Complete sends a request and returns the whole reply.
func (p *Provider) Complete(ctx context.Context, req gollmiver.Request) (*gollmiver.Response, error) {
	names := toolname.For(req)
	resp, wire, err := p.kit.Send(ctx, names.Wire(req), false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, p.kit.Fail(wire, resp.StatusCode, err)
	}
	var r chatResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, p.kit.FailBody(wire, resp.StatusCode, body, fmt.Errorf("decode reply: %w", err))
	}
	if ce := r.choiceError(); ce != nil {
		r.Error = ce
	}
	if r.Error != nil {
		e := p.kit.FailBody(wire, resp.StatusCode, body, errors.New("reply is an error"))
		e.Message, e.Code = r.Error.Message, r.Error.code()
		return nil, e
	}
	out, err := p.decode(r)
	if err != nil {
		return nil, p.kit.FailBody(wire, resp.StatusCode, body, err)
	}
	out.Wire = *wire
	names.Response(out)
	return out, nil
}

func cmpOr(a, b string) string { return cmp.Or(a, b) }

type errorBody struct {
	Error *apiError `json:"error"`
}

type apiError struct {
	Message string          `json:"message"`
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"`
}

// code returns the provider's error code, which some send as a number.
func (e *apiError) code() string {
	var s string
	if json.Unmarshal(e.Code, &s) == nil && s != "" {
		return s
	}
	if len(e.Code) > 0 && string(e.Code) != "null" {
		return string(e.Code)
	}
	return e.Type
}

var errNoChoices = errors.New("reply has no choices")
