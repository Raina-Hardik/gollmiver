// Package gemini is the driver for Google's Gemini API (generateContent).
// Import it to register the "gemini" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/gemini"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "gemini", Model: "gemini-3.6-flash", APIKey: key})
//
// Thought signatures on function calls and text are kept and sent back
// unchanged, which Gemini requires for multi-turn tool use.
package gemini

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
	"github.com/agnisys/gollmiver/internal/toolname"
	_ "github.com/agnisys/gollmiver/quirk"
)

// Name is the driver's registered name.
const Name = "gemini"

// BaseURL is the Gemini API endpoint.
const BaseURL = "https://generativelanguage.googleapis.com"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
}

// Provider is a Gemini provider.
type Provider struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// New returns a Gemini provider.
func New(cfg gollmiver.Config) (*Provider, error) {
	cfg.Name = cmp.Or(cfg.Name, Name)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, BaseURL), "/")
	if _, err := gollmiver.Spec(Name, cfg.Model, cfg.Matrix); err != nil {
		return nil, err
	}
	p := &Provider{cfg: cfg}
	p.kit = &driverkit.Kit{
		Driver: Name,
		Config: cfg,
		Bulky:  []string{"contents", "tools", "systemInstruction"},
		Encode: func(req gollmiver.Request, spec gollmiver.ModelSpec, _ bool) (map[string]any, error) {
			return encode(req, spec)
		},
		NewRequest: func(ctx context.Context, body []byte, stream bool) (*http.Request, error) {
			// The model goes in the URL; take it from the body we built.
			var b struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(body, &b)
			url := base + "/v1beta/models/" + strings.TrimPrefix(b.Model, "models/") + ":generateContent"
			if stream {
				url = base + "/v1beta/models/" + strings.TrimPrefix(b.Model, "models/") + ":streamGenerateContent?alt=sse"
			}
			hr, err := driverkit.NewJSONRequest(ctx, url, stripModel(body), stream)
			if err != nil {
				return nil, err
			}
			if cfg.APIKey != "" {
				hr.Header.Set("x-goog-api-key", cfg.APIKey)
			}
			return hr, nil
		},
		ParseError: func(body []byte) (string, string) {
			var r response
			if json.Unmarshal(body, &r) != nil || r.Error == nil {
				return "", ""
			}
			return r.Error.Status, r.Error.Message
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
	var r response
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, p.kit.FailBody(wire, resp.StatusCode, body, fmt.Errorf("decode reply: %w", err))
	}
	if r.Error != nil {
		e := p.kit.FailBody(wire, resp.StatusCode, body, fmt.Errorf("reply is an error"))
		e.Code, e.Message = r.Error.Status, r.Error.Message
		return nil, e
	}
	var acc accumulator
	acc.add(r)
	out := acc.response()
	out.Wire = *wire
	names.Response(out)
	return out, nil
}

// stripModel removes the "model" key encode put in the body for the URL;
// Gemini takes the model only in the path.
func stripModel(body []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	delete(m, "model")
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}
