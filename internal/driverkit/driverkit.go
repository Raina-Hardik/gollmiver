// Package driverkit is the request lifecycle every HTTP driver shares:
// resolve the model's spec, apply quirks, encode, send, turn failures into
// *gollmiver.Error, and, with fallback on, recover from one rejection.
package driverkit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/agnisys/gollmiver"
)

// Kit holds what differs between drivers.
type Kit struct {
	Driver string
	Config gollmiver.Config

	// Check runs after quirks and before encoding, e.g. to require a
	// field. Optional.
	Check func(req gollmiver.Request) error

	// Encode builds the request body.
	Encode func(req gollmiver.Request, spec gollmiver.ModelSpec, stream bool) (map[string]any, error)

	// NewRequest builds the HTTP request carrying body.
	NewRequest func(ctx context.Context, body []byte, stream bool) (*http.Request, error)

	// ParseError reads the provider's error code and message from an
	// error body. Empty results are fine.
	ParseError func(body []byte) (code, message string)

	// Bulky lists body fields left out of Wire.Sent, e.g. "messages".
	Bulky []string
}

// Spec resolves the spec for model.
func (k *Kit) Spec(model string) (gollmiver.ModelSpec, error) {
	return gollmiver.Spec(k.Driver, model, k.Config.Matrix)
}

// Send runs the lifecycle up to a successful HTTP response, which the
// caller must close. The returned Wire is filled in either way.
func (k *Kit) Send(ctx context.Context, req gollmiver.Request, stream bool) (*http.Response, *gollmiver.Wire, error) {
	wire := &gollmiver.Wire{}
	req.Model = cmp.Or(req.Model, k.Config.Model)
	if req.Model == "" {
		return nil, wire, k.Fail(wire, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	spec, err := k.Spec(req.Model)
	if err != nil {
		return nil, wire, k.Fail(wire, 0, err)
	}
	if wire.Adjustments, err = gollmiver.ApplyQuirks(&req, spec, k.Config.Fallback, k.Config.Logger); err != nil {
		return nil, wire, k.Fail(wire, 0, err)
	}
	adj, err := gollmiver.CheckEffort(&req, spec, k.Config.Fallback, k.Config.Logger)
	if err != nil {
		return nil, wire, k.Fail(wire, 0, err)
	}
	wire.Adjustments = append(wire.Adjustments, adj...)

	recovered := false
	for {
		if k.Check != nil {
			if err := k.Check(req); err != nil {
				return nil, wire, k.Fail(wire, 0, err)
			}
		}
		body, err := k.Encode(req, spec, stream)
		if err != nil {
			return nil, wire, k.Fail(wire, 0, err)
		}
		wire.Sent = k.sent(body)
		resp, err := k.post(ctx, body, stream, wire)
		if err != nil {
			wire.Attempts = append(wire.Attempts, gollmiver.Attempt{Err: err.Error()})
			e := k.Fail(wire, 0, err)
			e.Wire.Attempts[len(e.Wire.Attempts)-1].Class = e.Class()
			wire.Attempts[len(wire.Attempts)-1].Class = e.Class()
			return nil, wire, e
		}
		if resp.StatusCode < 300 {
			wire.Attempts = append(wire.Attempts, gollmiver.Attempt{StatusCode: resp.StatusCode})
			return resp, wire, nil
		}
		rejected := k.httpError(resp, wire)
		if !k.Config.Fallback || recovered || resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return nil, wire, rejected
		}
		adj := gollmiver.RecoverQuirks(&req, spec, rejected, k.Config.Logger)
		if len(adj) == 0 {
			return nil, wire, rejected
		}
		wire.Adjustments = append(wire.Adjustments, adj...)
		recovered = true
	}
}

// SendBody posts body as JSON, without spec, quirks or fallback, for
// endpoints other than chat. The caller must close a successful response.
func (k *Kit) SendBody(ctx context.Context, body map[string]any) (*http.Response, *gollmiver.Wire, error) {
	return k.SendRaw(ctx, k.sent(body), func(ctx context.Context) (*http.Request, error) {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		return k.NewRequest(ctx, data, false)
	})
}

// SendRaw sends the request build makes, e.g. a multipart upload. sent is
// what to report in Wire.Sent. The caller must close a successful response.
func (k *Kit) SendRaw(ctx context.Context, sent map[string]any, build func(context.Context) (*http.Request, error)) (*http.Response, *gollmiver.Wire, error) {
	wire := &gollmiver.Wire{Sent: sent}
	hr, err := build(ctx)
	var resp *http.Response
	if err == nil {
		resp, err = k.client().Do(hr)
	}
	if err != nil {
		wire.Attempts = append(wire.Attempts, gollmiver.Attempt{Err: err.Error()})
		e := k.Fail(wire, 0, err)
		e.Wire.Attempts[len(e.Wire.Attempts)-1].Class = e.Class()
		return nil, wire, e
	}
	if resp.StatusCode >= 300 {
		return nil, wire, k.httpError(resp, wire)
	}
	wire.Attempts = append(wire.Attempts, gollmiver.Attempt{StatusCode: resp.StatusCode})
	return resp, wire, nil
}

func (k *Kit) client() *http.Client {
	if k.Config.HTTPClient != nil {
		return k.Config.HTTPClient
	}
	return http.DefaultClient
}

// post sends body as one HTTP attempt. Config.OnSend sees the exact bytes
// just before they go out.
func (k *Kit) post(ctx context.Context, body map[string]any, stream bool, wire *gollmiver.Wire) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	hr, err := k.NewRequest(ctx, data, stream)
	if err != nil {
		return nil, err
	}
	if k.Config.OnSend != nil {
		k.Config.OnSend(gollmiver.SendEvent{
			Attempt: gollmiver.AttemptBase(ctx) + len(wire.Attempts) + 1,
			Body:    slices.Clone(data),
			Wire:    CloneWire(*wire),
		})
	}
	return k.client().Do(hr)
}

// NewJSONRequest is a POST of a JSON body, the usual NewRequest.
func NewJSONRequest(ctx context.Context, url string, body []byte, stream bool) (*http.Request, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	if stream {
		hr.Header.Set("Accept", "text/event-stream")
	}
	return hr, nil
}

// httpError reads a non-2xx reply into an *Error and records the attempt.
func (k *Kit) httpError(resp *http.Response, wire *gollmiver.Wire) *gollmiver.Error {
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	e := &gollmiver.Error{
		Driver:     k.Driver,
		StatusCode: resp.StatusCode,
		RetryAfter: RetryAfter(resp.Header.Get("Retry-After")),
		Body:       string(body),
	}
	if k.ParseError != nil {
		e.Code, e.Message = k.ParseError(body)
	}
	e.Message = cmp.Or(e.Message, http.StatusText(resp.StatusCode))
	wire.Attempts = append(wire.Attempts, gollmiver.Attempt{
		StatusCode: resp.StatusCode,
		Err:        e.Message,
		Class:      e.Class(),
		RetryAfter: e.RetryAfter,
	})
	e.Wire = CloneWire(*wire)
	return e
}

// Fail wraps err in an *Error carrying a copy of wire.
func (k *Kit) Fail(wire *gollmiver.Wire, status int, err error) *gollmiver.Error {
	return &gollmiver.Error{Driver: k.Driver, StatusCode: status, Wire: CloneWire(*wire), Err: err}
}

// FailBody is Fail with the reply body attached.
func (k *Kit) FailBody(wire *gollmiver.Wire, status int, body []byte, err error) *gollmiver.Error {
	e := k.Fail(wire, status, err)
	e.Body = Truncate(body)
	return e
}

func (k *Kit) sent(body map[string]any) map[string]any {
	out := make(map[string]any, len(body))
	for key, v := range body {
		if !slices.Contains(k.Bulky, key) {
			out[key] = v
		}
	}
	return out
}

// CloneWire copies the slices so a later attempt doesn't change an error
// already handed out.
func CloneWire(w gollmiver.Wire) gollmiver.Wire {
	w.Adjustments = slices.Clone(w.Adjustments)
	w.Attempts = slices.Clone(w.Attempts)
	return w
}

// MaxBody caps how much of a reply body is kept on an error.
const MaxBody = 64 << 10

// Truncate returns b as a string, at most MaxBody bytes.
func Truncate(b []byte) string {
	if len(b) > MaxBody {
		b = b[:MaxBody]
	}
	return string(b)
}

// RetryAfter parses a Retry-After header: seconds or an HTTP date.
func RetryAfter(v string) time.Duration {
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
