// Package anthropic is the driver for Anthropic's Messages API. Import it to
// register the "anthropic" driver:
//
//	import _ "github.com/agnisys/gollmiver/provider/anthropic"
//
//	p, err := gollmiver.New(gollmiver.Config{Driver: "anthropic", Model: "claude-haiku-5-5", APIKey: key})
//
// It speaks API version 2026-10-21, which rejects temperature and top_p on
// every model, and requires max_tokens. Both surface as errors before
// sending, unless fallback is on.
//
// Reasoning effort maps to output_config.effort; "none" turns thinking off
// where the model allows it. On current models thinking text comes back
// empty unless requested; set it with
// Extra: {"thinking": {"type": "adaptive", "display": "summarized"}}.
package anthropic

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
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
const Name = "anthropic"

// BaseURL is Anthropic's API endpoint.
const BaseURL = "https://api.anthropic.com"

// Version is the API version sent in the anthropic-version header.
const Version = "2026-10-21"

//go:embed defaults.toml
var defaults []byte

func init() {
	gollmiver.RegisterDefaults(defaults)
	gollmiver.Register(Name, func(cfg gollmiver.Config) (gollmiver.Provider, error) {
		return New(cfg)
	})
}

// Provider is an Anthropic provider.
type Provider struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// New returns an Anthropic provider.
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
		Bulky:  []string{"messages", "tools", "system"},
		Check:  check,
		Encode: func(req gollmiver.Request, spec gollmiver.ModelSpec, stream bool) (map[string]any, error) {
			return encode(req, spec, stream)
		},
		NewRequest: func(ctx context.Context, body []byte, stream bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/v1/messages", body, stream)
			if err != nil {
				return nil, err
			}
			hr.Header.Set("anthropic-version", Version)
			if cfg.APIKey != "" {
				hr.Header.Set("x-api-key", cfg.APIKey)
			}
			return hr, nil
		},
		ParseError: parseError,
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
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, p.kit.FailBody(wire, resp.StatusCode, body, fmt.Errorf("decode reply: %w", err))
	}
	if m.Type == "error" && m.Error != nil {
		e := p.kit.FailBody(wire, resp.StatusCode, body, errors.New("reply is an error"))
		e.Code, e.Message = m.Error.Type, m.Error.Message
		return nil, e
	}
	out := m.response()
	out.Wire = *wire
	names.Response(out)
	return out, nil
}

// check enforces what the API requires or lacks, after quirks had their
// chance to fix it.
func check(req gollmiver.Request) error {
	if req.MaxTokens == nil {
		return fmt.Errorf("%w: max_tokens (Anthropic requires it)", gollmiver.ErrMissingParam)
	}
	if req.Seed != nil {
		return fmt.Errorf("%w: seed", gollmiver.ErrUnsupported)
	}
	if rf := req.ResponseFormat; rf != nil && rf.Schema == nil {
		return fmt.Errorf("%w: JSON output without a schema", gollmiver.ErrUnsupported)
	}
	if r := req.Reasoning; r != nil && r.BudgetTokens != nil {
		if b := *r.BudgetTokens; b < 1024 || b >= *req.MaxTokens {
			return fmt.Errorf("%w: thinking budget %d must be at least 1024 and below max_tokens %d", gollmiver.ErrUnsupported, b, *req.MaxTokens)
		}
	}
	return nil
}

func parseError(body []byte) (code, msg string) {
	var m message
	if json.Unmarshal(body, &m) != nil || m.Error == nil {
		return "", ""
	}
	return m.Error.Type, m.Error.Message
}
