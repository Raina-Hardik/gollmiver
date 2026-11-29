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
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/agnisys/gollmiver"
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

	// NoStreamUsage leaves out stream_options.include_usage, for servers
	// that reject it.
	NoStreamUsage bool
}

// Provider is an OpenAI-compatible provider.
type Provider struct {
	cfg     gollmiver.Config
	dialect Dialect
	baseURL string
}

// New returns a provider for a plain OpenAI-compatible API.
// Config.BaseURL is required.
func New(cfg gollmiver.Config) (*Provider, error) {
	return NewDialect(cfg, Dialect{Driver: Name})
}

// NewDialect returns a provider for an OpenAI-compatible API with the
// given dialect.
func NewDialect(cfg gollmiver.Config, d Dialect) (*Provider, error) {
	if cfg.Name == "" {
		cfg.Name = d.Driver
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = http.DefaultClient
	}
	base := cmpOr(cfg.BaseURL, d.BaseURL)
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	if _, err := gollmiver.Spec(d.Driver, cfg.Model, cfg.Matrix); err != nil {
		return nil, err
	}
	return &Provider{cfg: cfg, dialect: d, baseURL: strings.TrimRight(base, "/")}, nil
}

// Name returns Config.Name.
func (p *Provider) Name() string { return p.cfg.Name }

// Capabilities reports the matrix capabilities of Config.Model.
func (p *Provider) Capabilities() gollmiver.Capabilities {
	s, _ := gollmiver.Spec(p.dialect.Driver, p.cfg.Model, p.cfg.Matrix)
	return s.Capabilities
}

// Complete sends a request and returns the whole reply.
func (p *Provider) Complete(ctx context.Context, req gollmiver.Request) (*gollmiver.Response, error) {
	resp, wire, err := p.send(ctx, req, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, p.fail(wire, 0, err)
	}
	var r chatResponse
	if err := json.Unmarshal(body, &r); err != nil {
		e := p.fail(wire, resp.StatusCode, fmt.Errorf("decode reply: %w", err))
		e.Body = truncate(body)
		return nil, e
	}
	if r.Error != nil {
		e := p.fail(wire, resp.StatusCode, errors.New("reply is an error"))
		e.Message, e.Code, e.Body = r.Error.Message, r.Error.code(), truncate(body)
		return nil, e
	}
	out, err := p.decode(r)
	if err != nil {
		e := p.fail(wire, resp.StatusCode, err)
		e.Body = truncate(body)
		return nil, e
	}
	out.Wire = *wire
	return out, nil
}

// send builds and posts the request. With fallback on, a rejected request
// is adjusted by quirks and sent once more. On success the caller owns
// resp.Body.
func (p *Provider) send(ctx context.Context, req gollmiver.Request, stream bool) (*http.Response, *gollmiver.Wire, error) {
	wire := &gollmiver.Wire{}
	req.Model = cmpOr(req.Model, p.cfg.Model)
	if req.Model == "" {
		return nil, wire, p.fail(wire, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	spec, err := gollmiver.Spec(p.dialect.Driver, req.Model, p.cfg.Matrix)
	if err != nil {
		return nil, wire, p.fail(wire, 0, err)
	}
	wire.Adjustments, err = gollmiver.ApplyQuirks(&req, spec, p.cfg.Fallback, p.cfg.Logger)
	if err != nil {
		return nil, wire, p.fail(wire, 0, err)
	}

	recovered := false
	for {
		body, err := p.encode(req, stream)
		if err != nil {
			return nil, wire, p.fail(wire, 0, err)
		}
		wire.Sent = sentParams(body)
		resp, err := p.post(ctx, body, stream)
		if err != nil {
			wire.Attempts = append(wire.Attempts, gollmiver.Attempt{Err: err.Error()})
			return nil, wire, p.fail(wire, 0, err)
		}
		if resp.StatusCode < 300 {
			wire.Attempts = append(wire.Attempts, gollmiver.Attempt{StatusCode: resp.StatusCode})
			return resp, wire, nil
		}
		rejected := p.httpError(resp, wire)
		if !p.cfg.Fallback || recovered || resp.StatusCode >= 500 || resp.StatusCode == 429 {
			return nil, wire, rejected
		}
		adj := gollmiver.RecoverQuirks(&req, spec, rejected, p.cfg.Logger)
		if len(adj) == 0 {
			return nil, wire, rejected
		}
		wire.Adjustments = append(wire.Adjustments, adj...)
		recovered = true
	}
}

func (p *Provider) post(ctx context.Context, body map[string]any, stream bool) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	if stream {
		hr.Header.Set("Accept", "text/event-stream")
	}
	if p.cfg.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	return p.cfg.HTTPClient.Do(hr)
}

// httpError reads a non-2xx reply into an *Error and records the attempt.
func (p *Provider) httpError(resp *http.Response, wire *gollmiver.Wire) *gollmiver.Error {
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	e := &gollmiver.Error{
		Driver:     p.dialect.Driver,
		StatusCode: resp.StatusCode,
		RetryAfter: retryAfter(resp.Header.Get("Retry-After")),
		Body:       string(body),
	}
	var eb errorBody
	if json.Unmarshal(body, &eb) == nil && eb.Error != nil {
		e.Message = eb.Error.Message
		e.Code = eb.Error.code()
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	wire.Attempts = append(wire.Attempts, gollmiver.Attempt{
		StatusCode: resp.StatusCode,
		Err:        e.Message,
		RetryAfter: e.RetryAfter,
	})
	e.Wire = cloneWire(*wire)
	return e
}

func (p *Provider) fail(wire *gollmiver.Wire, status int, err error) *gollmiver.Error {
	return &gollmiver.Error{Driver: p.dialect.Driver, StatusCode: status, Wire: cloneWire(*wire), Err: err}
}

// cloneWire copies the slices so a later attempt doesn't change an error
// already handed out.
func cloneWire(w gollmiver.Wire) gollmiver.Wire {
	w.Adjustments = append([]gollmiver.Adjustment(nil), w.Adjustments...)
	w.Attempts = append([]gollmiver.Attempt(nil), w.Attempts...)
	return w
}

// sentParams is the body without its bulky fields.
func sentParams(body map[string]any) map[string]any {
	out := make(map[string]any, len(body))
	for k, v := range body {
		if k != "messages" && k != "tools" {
			out[k] = v
		}
	}
	return out
}

const maxBody = 64 << 10

func truncate(b []byte) string {
	if len(b) > maxBody {
		b = b[:maxBody]
	}
	return string(b)
}

// retryAfter parses a Retry-After header: seconds or an HTTP date.
func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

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
