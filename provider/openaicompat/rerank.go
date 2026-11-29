package openaicompat

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
)

// Reranker calls a Cohere/Jina-style /rerank endpoint, as served by vLLM
// and other OpenAI-compatible servers.
type Reranker struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// NewReranker returns a reranker for a server with the given dialect.
func NewReranker(cfg gollmiver.Config, d Dialect) (*Reranker, error) {
	cfg.Name = cmp.Or(cfg.Name, d.Driver)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, d.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	return &Reranker{cfg: cfg, kit: &driverkit.Kit{
		Driver: d.Driver,
		Config: cfg,
		Bulky:  []string{"documents", "query"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/rerank", body, false)
			if err == nil && cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, err
		},
		ParseError: parseOpenAIError,
	}}, nil
}

// Name returns Config.Name.
func (r *Reranker) Name() string { return r.cfg.Name }

// Rerank scores documents against the query, most relevant first.
func (r *Reranker) Rerank(ctx context.Context, req gollmiver.RerankRequest) (*gollmiver.RerankResponse, error) {
	model := cmp.Or(req.Model, r.cfg.Model)
	if model == "" {
		return nil, r.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	body := map[string]any{"model": model, "query": req.Query, "documents": req.Documents}
	if req.TopN != nil {
		body["top_n"] = *req.TopN
	}
	maps.Copy(body, req.Extra)
	resp, wire, err := r.kit.SendBody(ctx, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, r.kit.Fail(wire, resp.StatusCode, err)
	}
	var rr struct {
		Model   string `json:"model"`
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"results"`
		Usage *struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &rr); err != nil {
		return nil, r.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	out := &gollmiver.RerankResponse{Model: cmp.Or(rr.Model, model), Wire: *wire}
	if rr.Usage != nil {
		out.Usage = gollmiver.Usage{InputTokens: rr.Usage.TotalTokens, TotalTokens: rr.Usage.TotalTokens}
	}
	for _, x := range rr.Results {
		if x.Index < 0 || x.Index >= len(req.Documents) {
			return nil, r.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("result index %d out of range", x.Index))
		}
		out.Results = append(out.Results, gollmiver.RerankResult{Index: x.Index, Score: x.RelevanceScore})
	}
	slices.SortStableFunc(out.Results, func(a, b gollmiver.RerankResult) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}
