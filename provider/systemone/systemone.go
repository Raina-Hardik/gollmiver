// Package systemone is the driver for the System One decision protocol
// (POST /v1/systemone), spoken by TypeSafe's Jev and by Jev-compatible
// servers for Laya and Cloudflare's Clef. Import it to register the
// "systemone" decider:
//
//	import _ "github.com/agnisys/gollmiver/provider/systemone"
//
//	d, err := gollmiver.NewDecider(gollmiver.Config{Driver: "systemone", Model: "jev", APIKey: key})
//
// The wire format follows litellm's documentation of System One; it has
// not been checked against a live server, and the default endpoint and the
// Bearer auth header are unverified. Set Config.BaseURL for self-hosted
// servers.
//
// Confidence scales differ between models (Laya and Jev compute them
// differently), so answers carry the model in Answer.Scale.
package systemone

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
)

// Name is the driver's registered name.
const Name = "systemone"

// BaseURL is TypeSafe's API, which serves Jev. Unverified.
const BaseURL = "https://api.typesafe.ai"

func init() {
	gollmiver.RegisterDecider(Name, func(cfg gollmiver.Config) (gollmiver.Decider, error) {
		return New(cfg)
	})
}

// Decider calls a System One server.
type Decider struct {
	cfg gollmiver.Config
	kit *driverkit.Kit
}

// New returns a System One decider.
func New(cfg gollmiver.Config) (*Decider, error) {
	cfg.Name = cmp.Or(cfg.Name, Name)
	base := strings.TrimSuffix(strings.TrimRight(cmp.Or(cfg.BaseURL, BaseURL), "/"), "/v1")
	return &Decider{cfg: cfg, kit: &driverkit.Kit{
		Driver: Name,
		Config: cfg,
		Bulky:  []string{"state", "questions", "images"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/v1/systemone", body, false)
			if err == nil && cfg.APIKey != "" {
				hr.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			return hr, err
		},
		ParseError: func(body []byte) (string, string) {
			var eb struct {
				Error json.RawMessage `json:"error"`
			}
			if json.Unmarshal(body, &eb) != nil || len(eb.Error) == 0 {
				return "", ""
			}
			var obj struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Code    any    `json:"code"`
			}
			if json.Unmarshal(eb.Error, &obj) == nil && obj.Message != "" {
				return cmp.Or(obj.Type, fmt.Sprint(obj.Code)), obj.Message
			}
			var s string
			_ = json.Unmarshal(eb.Error, &s)
			return "", s
		},
	}}, nil
}

// Name returns Config.Name.
func (d *Decider) Name() string { return d.cfg.Name }

// Decide answers the questions.
func (d *Decider) Decide(ctx context.Context, req gollmiver.DecideRequest) (*gollmiver.DecideResponse, error) {
	fail := func(err error) error { return d.kit.Fail(&gollmiver.Wire{}, 0, err) }
	model := cmp.Or(req.Model, d.cfg.Model)
	if model == "" {
		return nil, fail(fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	body := map[string]any{"model": model}

	var text []string
	var images []string
	for _, p := range req.Input {
		switch pt := p.(type) {
		case gollmiver.TextPart:
			text = append(text, pt.Text)
		case gollmiver.ImagePart:
			url := pt.URL
			if url == "" {
				url = "data:" + pt.MediaType + ";base64," + base64.StdEncoding.EncodeToString(pt.Data)
			}
			images = append(images, url)
		default:
			return nil, fail(fmt.Errorf("%w: input part %T", gollmiver.ErrUnsupported, p))
		}
	}
	switch {
	case len(text) > 0 && req.Data != nil:
		return nil, fail(fmt.Errorf("%w: System One takes text or data as state, not both", gollmiver.ErrUnsupported))
	case len(text) > 0:
		body["state"] = strings.Join(text, "\n\n")
	case req.Data != nil:
		body["state"] = req.Data
	case len(images) == 0:
		return nil, fail(fmt.Errorf("%w: input", gollmiver.ErrMissingParam))
	}
	if len(images) > 0 {
		body["images"] = images
	}

	questions := map[string]any{}
	for _, q := range req.Questions {
		if q.Name == "" {
			return nil, fail(fmt.Errorf("%w: System One questions need a name", gollmiver.ErrMissingParam))
		}
		if _, dup := questions[q.Name]; dup {
			return nil, fail(fmt.Errorf("%w: duplicate question name %q", gollmiver.ErrUnsupported, q.Name))
		}
		m := map[string]any{}
		if q.Instructions != "" {
			m["instructions"] = q.Instructions
		}
		switch q.Kind {
		case gollmiver.QuestionPredicate:
			m["type"] = "noul"
		case gollmiver.QuestionChoice:
			m["type"] = "choice"
			criteria := map[string]string{}
			for _, c := range q.Choices {
				criteria[c.Value] = cmp.Or(c.Description, c.Value)
			}
			m["criteria"] = criteria
		case gollmiver.QuestionScore:
			m["type"] = "score"
			levels := make([]string, len(q.Levels))
			for i, l := range q.Levels {
				levels[i] = cmp.Or(l.Description, l.Label)
			}
			m["criteria"] = levels
		default:
			return nil, fail(fmt.Errorf("%w: question kind %q", gollmiver.ErrUnsupported, q.Kind))
		}
		questions[q.Name] = m
	}
	body["questions"] = questions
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
		Answers map[string]struct {
			Type          string             `json:"type"`
			Noul          float64            `json:"noul"`
			Choice        string             `json:"choice"`
			Score         float64            `json:"score"`
			Confidence    *float64           `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, d.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	out := &gollmiver.DecideResponse{Model: cmp.Or(r.Model, model), Wire: *wire, Usage: gollmiver.Usage{
		InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens, TotalTokens: r.Usage.InputTokens + r.Usage.OutputTokens,
	}}
	scale := Name + "/" + out.Model
	for _, q := range req.Questions {
		a, ok := r.Answers[q.Name]
		ans := gollmiver.Answer{Name: q.Name, Kind: q.Kind, Scale: scale, Refused: !ok}
		if ok {
			ans.Confidence = a.Confidence
			switch q.Kind {
			case gollmiver.QuestionPredicate:
				ans.Probability = a.Noul
			case gollmiver.QuestionChoice:
				ans.Choice = a.Choice
				for _, c := range q.Choices {
					if p, ok := a.Probabilities[c.Value]; ok {
						ans.Probabilities = append(ans.Probabilities, gollmiver.Outcome{Value: c.Value, Probability: p})
					}
				}
			case gollmiver.QuestionScore:
				ans.Score = a.Score
				keys := make([]int, 0, len(a.Probabilities))
				for k := range a.Probabilities {
					if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(q.Levels) {
						keys = append(keys, i)
					}
				}
				sort.Ints(keys)
				for _, i := range keys {
					ans.Probabilities = append(ans.Probabilities, gollmiver.Outcome{
						Value: q.Levels[i].Label, Level: i, Probability: a.Probabilities[strconv.Itoa(i)],
					})
				}
			}
		}
		out.Answers = append(out.Answers, ans)
	}
	return out, nil
}
