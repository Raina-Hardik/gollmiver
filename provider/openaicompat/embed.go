package openaicompat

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
		return NewEmbedder(cfg, Dialect{Driver: Name})
	})
	gollmiver.RegisterImageGenerator(Name, func(cfg gollmiver.Config) (gollmiver.ImageGenerator, error) {
		return NewImageGenerator(cfg, Dialect{Driver: Name})
	})
	gollmiver.RegisterReranker(Name, func(cfg gollmiver.Config) (gollmiver.Reranker, error) {
		return NewReranker(cfg, Dialect{Driver: Name})
	})
	gollmiver.RegisterSpeaker(Name, func(cfg gollmiver.Config) (gollmiver.Speaker, error) {
		return NewAudio(cfg, Dialect{Driver: Name})
	})
	gollmiver.RegisterTranscriber(Name, func(cfg gollmiver.Config) (gollmiver.Transcriber, error) {
		return NewAudio(cfg, Dialect{Driver: Name})
	})
}

// Embedder calls an OpenAI-compatible /embeddings endpoint.
type Embedder struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// NewEmbedder returns an embedder for an OpenAI-compatible API with the
// given dialect.
func NewEmbedder(cfg gollmiver.Config, d Dialect) (*Embedder, error) {
	cfg.Name = cmp.Or(cfg.Name, d.Driver)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, d.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	return &Embedder{cfg: cfg, kit: &driverkit.Kit{
		Driver: d.Driver,
		Config: cfg,
		Bulky:  []string{"input"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/embeddings", body, false)
			if err == nil && cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, err
		},
		ParseError: func(body []byte) (string, string) {
			var eb errorBody
			if json.Unmarshal(body, &eb) != nil || eb.Error == nil {
				return "", ""
			}
			return eb.Error.code(), eb.Error.Message
		},
	}}, nil
}

// Name returns Config.Name.
func (e *Embedder) Name() string { return e.cfg.Name }

// Embed returns one vector per input.
func (e *Embedder) Embed(ctx context.Context, req gollmiver.EmbedRequest) (*gollmiver.EmbedResponse, error) {
	model := cmp.Or(req.Model, e.cfg.Model)
	if model == "" {
		return nil, e.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	body := map[string]any{"model": model, "input": req.Inputs, "encoding_format": "float"}
	if req.Dimensions != nil {
		body["dimensions"] = *req.Dimensions
	}
	maps.Copy(body, req.Extra)
	resp, wire, err := e.kit.SendBody(ctx, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, e.kit.Fail(wire, resp.StatusCode, err)
	}
	var r struct {
		Model string `json:"model"`
		Data  []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage *usage `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, e.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	if len(r.Data) != len(req.Inputs) {
		return nil, e.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("got %d embeddings for %d inputs", len(r.Data), len(req.Inputs)))
	}
	out := &gollmiver.EmbedResponse{Vectors: make([][]float32, len(r.Data)), Model: r.Model, Usage: r.Usage.toUsage(), Wire: *wire}
	for _, d := range r.Data {
		if d.Index < 0 || d.Index >= len(out.Vectors) {
			return nil, e.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("embedding index %d out of range", d.Index))
		}
		out.Vectors[d.Index] = d.Embedding
	}
	return out, nil
}
