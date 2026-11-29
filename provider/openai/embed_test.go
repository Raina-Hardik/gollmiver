package openai_test

import (
	"context"
	"errors"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
)

const embedModel = "text-embedding-3-small"

func embed(t *testing.T, cfg gollmiver.Config) (*gollmiver.EmbedResponse, error) {
	t.Helper()
	cfg.Driver = "openai"
	cfg.Model = embedModel
	e, err := gollmiver.NewEmbedder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e.Embed(context.Background(), gollmiver.EmbedRequest{Inputs: []string{"hello", "world"}, Dimensions: new(8)})
}

func TestRecordEmbed(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	r, err := embed(t, gollmiver.Config{APIKey: record.Key(t, "OPENAI_API_KEY"), HTTPClient: record.Client(t, "testdata/recorded/embed.json")})
	if err != nil || len(r.Vectors) != 2 || len(r.Vectors[0]) != 8 {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestRecordedEmbed(t *testing.T) {
	body, url := captureFile(t, "testdata/recorded/embed.json")
	r, err := embed(t, gollmiver.Config{BaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Vectors) != 2 || len(r.Vectors[0]) != 8 || r.Usage.InputTokens == 0 || r.Model == "" {
		t.Errorf("r = %+v", r)
	}
	if (*body)["dimensions"] != 8.0 || (*body)["encoding_format"] != "float" {
		t.Errorf("body = %v", *body)
	}
}

func TestEmbedNeedsModel(t *testing.T) {
	e, _ := gollmiver.NewEmbedder(gollmiver.Config{Driver: "openai"})
	_, err := e.Embed(context.Background(), gollmiver.EmbedRequest{Inputs: []string{"x"}})
	if !errors.Is(err, gollmiver.ErrMissingParam) {
		t.Errorf("err = %v", err)
	}
	if _, err := gollmiver.NewEmbedder(gollmiver.Config{Driver: "moonshot-nope"}); !errors.Is(err, gollmiver.ErrUnknownDriver) {
		t.Errorf("err = %v", err)
	}
}
