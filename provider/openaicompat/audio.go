package openaicompat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/driverkit"
)

// Audio calls OpenAI-compatible /audio/speech and /audio/transcriptions.
// It is both a gollmiver.Speaker and a gollmiver.Transcriber.
type Audio struct {
	cfg  gollmiver.Config
	base string
	kit  *driverkit.Kit
}

// NewAudio returns speech and transcription for an OpenAI-compatible API
// with the given dialect.
func NewAudio(cfg gollmiver.Config, d Dialect) (*Audio, error) {
	cfg.Name = cmp.Or(cfg.Name, d.Driver)
	base := strings.TrimRight(cmp.Or(cfg.BaseURL, d.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: Config.BaseURL is required", d.Driver)
	}
	a := &Audio{cfg: cfg, base: base}
	a.kit = &driverkit.Kit{
		Driver: d.Driver,
		Config: cfg,
		Bulky:  []string{"input"},
		NewRequest: func(ctx context.Context, body []byte, _ bool) (*http.Request, error) {
			hr, err := driverkit.NewJSONRequest(ctx, base+"/audio/speech", body, false)
			a.auth(hr)
			return hr, err
		},
		ParseError: parseOpenAIError,
	}
	return a, nil
}

func (a *Audio) auth(hr *http.Request) {
	if hr != nil && a.cfg.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+a.cfg.APIKey)
	}
}

// Name returns Config.Name.
func (a *Audio) Name() string { return a.cfg.Name }

var audioTypes = map[string]string{
	"mp3": "audio/mpeg", "opus": "audio/ogg", "aac": "audio/aac",
	"flac": "audio/flac", "wav": "audio/wav", "pcm": "audio/pcm",
}

// Speak turns text into speech.
func (a *Audio) Speak(ctx context.Context, req gollmiver.SpeechRequest) (*gollmiver.SpeechResponse, error) {
	model := cmp.Or(req.Model, a.cfg.Model)
	if model == "" {
		return nil, a.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	body := map[string]any{"model": model, "input": req.Input}
	if req.Voice != "" {
		body["voice"] = req.Voice
	}
	if req.Format != "" {
		body["response_format"] = req.Format
	}
	if req.Speed != nil {
		body["speed"] = *req.Speed
	}
	if req.Instructions != "" {
		body["instructions"] = req.Instructions
	}
	maps.Copy(body, req.Extra)
	resp, wire, err := a.kit.SendBody(ctx, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	audio, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, a.kit.Fail(wire, resp.StatusCode, err)
	}
	mt := cmp.Or(audioTypes[cmp.Or(req.Format, "mp3")], resp.Header.Get("Content-Type"))
	return &gollmiver.SpeechResponse{Audio: audio, MediaType: mt, Wire: *wire}, nil
}

// Transcribe turns speech into text.
func (a *Audio) Transcribe(ctx context.Context, req gollmiver.TranscriptionRequest) (*gollmiver.Transcription, error) {
	model := cmp.Or(req.Model, a.cfg.Model)
	if model == "" {
		return nil, a.kit.Fail(&gollmiver.Wire{}, 0, fmt.Errorf("%w: model", gollmiver.ErrMissingParam))
	}
	fields := map[string]string{"model": model, "response_format": "json"}
	if req.Language != "" {
		fields["language"] = req.Language
	}
	if req.Prompt != "" {
		fields["prompt"] = req.Prompt
	}
	maps.Copy(fields, req.Extra)
	sent := map[string]any{"file": fmt.Sprintf("%s (%d bytes)", cmp.Or(req.Filename, "audio"), len(req.Audio))}
	for k, v := range fields {
		sent[k] = v
	}
	resp, wire, err := a.kit.SendRaw(ctx, sent, func(ctx context.Context) (*http.Request, error) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		for k, v := range fields {
			if err := w.WriteField(k, v); err != nil {
				return nil, err
			}
		}
		fw, err := w.CreateFormFile("file", cmp.Or(req.Filename, "audio.mp3"))
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(req.Audio); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/audio/transcriptions", &buf)
		if err != nil {
			return nil, err
		}
		hr.Header.Set("Content-Type", w.FormDataContentType())
		a.auth(hr)
		return hr, nil
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, a.kit.Fail(wire, resp.StatusCode, err)
	}
	var r struct {
		Text  string `json:"text"`
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, a.kit.FailBody(wire, resp.StatusCode, data, fmt.Errorf("decode reply: %w", err))
	}
	out := &gollmiver.Transcription{Text: r.Text, Wire: *wire}
	if r.Usage != nil {
		out.Usage = gollmiver.Usage{InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens, TotalTokens: r.Usage.TotalTokens}
	}
	return out, nil
}
