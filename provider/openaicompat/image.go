package openaicompat

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
)

// ImageGenerator calls an OpenAI-compatible /images/generations endpoint.
type ImageGenerator struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// NewImageGenerator returns an image generator for an OpenAI-compatible
// API with the given dialect.
func NewImageGenerator(cfg gollmiver.Config, d Dialect) (*ImageGenerator, error) {
	cfg.Name = cmp.Or(cfg.Name, d.Driver)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, d.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	return &ImageGenerator{cfg: cfg, kit: &driverkit.Kit{
		Driver: d.Driver,
		Config: cfg,
		Bulky:  []string{"prompt"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/images/generations", body, false)
			if err == nil && cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, err
		},
		ParseError: parseOpenAIError,
	}}, nil
}

func parseOpenAIError(body []byte) (string, string) {
	var eb errorBody
	if json.Unmarshal(body, &eb) != nil || eb.Error == nil {
		return "", ""
	}
	return eb.Error.code(), eb.Error.Message
}

// Name returns Config.Name.
func (g *ImageGenerator) Name() string { return g.cfg.Name }

// GenerateImage makes images from a prompt.
func (g *ImageGenerator) GenerateImage(ctx context.Context, req gollmiver.ImageRequest) (*gollmiver.ImageResponse, error) {
	model := cmp.Or(req.Model, g.cfg.Model)
	if model == "" {
		return nil, g.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	body := map[string]any{"model": model, "prompt": req.Prompt}
	if req.N != nil {
		body["n"] = *req.N
	}
	if req.Size != "" {
		body["size"] = req.Size
	}
	if req.Quality != "" {
		body["quality"] = req.Quality
	}
	if req.Format != "" {
		body["output_format"] = req.Format
	}
	maps.Copy(body, req.Extra)
	resp, wire, err := g.kit.SendBody(ctx, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, g.kit.Fail(wire, resp.StatusCode, err)
	}
	var r struct {
		OutputFormat string `json:"output_format"`
		Data         []struct {
			B64JSON       string `json:"b64_json"`
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, g.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	out := &gollmiver.ImageResponse{Model: model, Wire: *wire}
	if r.Usage != nil {
		out.Usage = gollmiver.Usage{InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens, TotalTokens: r.Usage.TotalTokens}
	}
	mediaType := "image/" + cmp.Or(r.OutputFormat, req.Format, "png")
	for _, d := range r.Data {
		img := gollmiver.GeneratedImage{URL: d.URL, RevisedPrompt: d.RevisedPrompt}
		if d.B64JSON != "" {
			b, err := base64.StdEncoding.DecodeString(d.B64JSON)
			if err != nil {
				return nil, g.kit.Fail(wire, resp.StatusCode, fmt.Errorf("decode image: %w", err))
			}
			img.Data, img.MediaType = b, mediaType
		}
		out.Images = append(out.Images, img)
	}
	return out, nil
}
