package openai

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

// Decider calls OpenAI's Decisions API (POST /v1/decisions).
type Decider struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// NewDecider returns an OpenAI decider.
func NewDecider(cfg gollmiver.Config) (*Decider, error) {
	cfg.Name = cmp.Or(cfg.Name, Name)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, BaseURL), "/")
	return &Decider{cfg: cfg, kit: &driverkit.Kit{
		Driver: Name,
		Config: cfg,
		Bulky:  []string{"input", "questions"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/decisions", body, false)
			if err == nil && cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, err
		},
		ParseError: func(body []byte) (string, string) {
			var eb struct {
				Error *struct {
					Message string `json:"message"`
					Type    string `json:"type"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			if json.Unmarshal(body, &eb) != nil || eb.Error == nil {
				return "", ""
			}
			return cmp.Or(eb.Error.Code, eb.Error.Type), eb.Error.Message
		},
	}}, nil
}

// Name returns Config.Name.
func (d *Decider) Name() string { return d.cfg.Name }

// Decide answers the questions.
func (d *Decider) Decide(ctx context.Context, req gollmiver.DecideRequest) (*gollmiver.DecideResponse, error) {
	model := cmp.Or(req.Model, d.cfg.Model)
	if model == "" {
		return nil, d.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	content, err := decisionContent(req)
	if err != nil {
		return nil, d.kit.Fail(&gollmiver.Wire{}, 0, err)
	}
	questions := make([]map[string]any, len(req.Questions))
	for i, q := range req.Questions {
		m := map[string]any{"type": string(q.Kind), "instructions": q.Instructions}
		if q.Name != "" {
			m["name"] = q.Name
		}
		switch q.Kind {
		case gollmiver.QuestionPredicate:
		case gollmiver.QuestionChoice:
			cs := make([]map[string]any, len(q.Choices))
			for j, c := range q.Choices {
				cs[j] = map[string]any{"value": c.Value}
				if c.Description != "" {
					cs[j]["description"] = c.Description
				}
			}
			m["choices"] = cs
		case gollmiver.QuestionScore:
			ls := make([]map[string]any, len(q.Levels))
			for j, l := range q.Levels {
				ls[j] = map[string]any{"label": l.Label}
				if l.Description != "" {
					ls[j]["description"] = l.Description
				}
			}
			m["levels"] = ls
		default:
			return nil, d.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: question kind %q", gollmiver.ErrUnsupported, q.Kind))
		}
		questions[i] = m
	}
	body := map[string]any{
		"model":     model,
		"input":     []map[string]any{{"role": "user", "content": content}},
		"questions": questions,
	}
	maps.Copy(body, req.Extra)
	resp, wire, err := d.kit.SendBody(ctx, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, d.kit.Fail(wire, resp.StatusCode, err)
	}
	var r struct {
		Model   string `json:"model"`
		Answers []struct {
			Type          string   `json:"type"`
			Name          string   `json:"name"`
			Probability   float64  `json:"probability"`
			Choice        any      `json:"choice"`
			Score         float64  `json:"score"`
			Confidence    *float64 `json:"confidence"`
			Probabilities []struct {
				Value       any     `json:"value"`
				Label       string  `json:"label"`
				Probability float64 `json:"probability"`
			} `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			TotalTokens        int `json:"total_tokens"`
			InputTokensDetails struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, d.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	if len(r.Answers) != len(req.Questions) {
		return nil, d.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("got %d answers for %d questions", len(r.Answers), len(req.Questions)))
	}
	out := &gollmiver.DecideResponse{Model: cmp.Or(r.Model, model), Wire: *wire, Usage: gollmiver.Usage{
		InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens, TotalTokens: r.Usage.TotalTokens,
		CacheReadTokens: r.Usage.InputTokensDetails.CachedTokens,
	}}
	scale := Name + "/" + out.Model
	for i, a := range r.Answers {
		ans := gollmiver.Answer{Name: req.Questions[i].Name, Kind: req.Questions[i].Kind, Scale: scale, Confidence: a.Confidence}
		switch a.Type {
		case "refusal":
			ans.Refused = true
		case "predicate":
			ans.Probability = a.Probability
		case "choice":
			ans.Choice = fmt.Sprint(a.Choice)
		case "score":
			ans.Score = a.Score
		}
		for _, p := range a.Probabilities {
			o := gollmiver.Outcome{Value: fmt.Sprint(p.Value), Probability: p.Probability}
			if a.Type == "score" {
				if n, ok := p.Value.(float64); ok {
					o.Level = int(n)
				}
				o.Value = p.Label
			}
			ans.Probabilities = append(ans.Probabilities, o)
		}
		out.Answers = append(out.Answers, ans)
	}
	return out, nil
}

// decisionContent turns the input into Decisions API content parts.
func decisionContent(req gollmiver.DecideRequest) ([]map[string]any, error) {
	var content []map[string]any
	for _, p := range req.Input {
		switch pt := p.(type) {
		case gollmiver.TextPart:
			content = append(content, map[string]any{"type": "input_text", "text": pt.Text})
		case gollmiver.ImagePart:
			url := pt.URL
			if url == "" {
				url = "data:" + pt.MediaType + ";base64," + base64.StdEncoding.EncodeToString(pt.Data)
			}
			img := map[string]any{"type": "input_image", "image_url": url}
			if pt.Detail != "" {
				img["detail"] = pt.Detail
			}
			content = append(content, img)
		default:
			return nil, fmt.Errorf("%w: input part %T", gollmiver.ErrUnsupported, p)
		}
	}
	if req.Data != nil {
		content = append(content, map[string]any{"type": "input_json", "data": req.Data})
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("%w: input", gollmiver.ErrMissingParam)
	}
	return content, nil
}
