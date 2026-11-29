package gemini

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
)

func init() {
	gollmiver.RegisterEmbedder(Name, func(cfg gollmiver.Config) (gollmiver.Embedder, error) {
		return NewEmbedder(cfg)
	})
}

// Embedder calls Gemini's batchEmbedContents.
type Embedder struct {
	cfg  gollmiver.Config
	base string
}

// NewEmbedder returns a Gemini embedder.
func NewEmbedder(cfg gollmiver.Config) (*Embedder, error) {
	cfg.Name = cmp.Or(cfg.Name, Name)
	return &Embedder{cfg: cfg, base: strings.TrimRight(cmp.Or(cfg.BaseURL, BaseURL), "/")}, nil
}

// Name returns Config.Name.
func (e *Embedder) Name() string { return e.cfg.Name }

// Embed returns one vector per input.
func (e *Embedder) Embed(ctx context.Context, req gollmiver.EmbedRequest) (*gollmiver.EmbedResponse, error) {
	model := strings.TrimPrefix(cmp.Or(req.Model, e.cfg.Model), "models/")
	kit := &driverkit.Kit{
		Driver: Name,
		Config: e.cfg,
		Bulky:  []string{"requests"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, e.base+"/v1beta/models/"+model+":batchEmbedContents", body, false)
			if err == nil && e.cfg.APIKey != "" {
				hr.Header.Set("x-goog-api-key", e.cfg.APIKey)
			}
			return hr, err
		},
		ParseError: func(body []byte) (string, string) {
			var r response
			if json.Unmarshal(body, &r) != nil || r.Error == nil {
				return "", ""
			}
			return r.Error.Status, r.Error.Message
		},
	}
	if model == "" {
		return nil, kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	reqs := make([]map[string]any, len(req.Inputs))
	for i, in := range req.Inputs {
		r := map[string]any{"model": "models/" + model, "content": map[string]any{"parts": []map[string]any{{"text": in}}}}
		if req.Dimensions != nil {
			r["outputDimensionality"] = *req.Dimensions
		}
		maps.Copy(r, req.Extra) // per-request fields, e.g. taskType
		reqs[i] = r
	}
	resp, wire, err := kit.SendBody(ctx, map[string]any{"requests": reqs})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, kit.Fail(wire, resp.StatusCode, err)
	}
	var r struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	if len(r.Embeddings) != len(req.Inputs) {
		return nil, kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("got %d embeddings for %d inputs", len(r.Embeddings), len(req.Inputs)))
	}
	out := &gollmiver.EmbedResponse{Vectors: make([][]float32, len(r.Embeddings)), Model: model, Wire: *wire}
	for i, em := range r.Embeddings {
		out.Vectors[i] = em.Values
	}
	return out, nil
}
