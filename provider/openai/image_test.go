package openai_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
)

const imageModel = "gpt-image-1-mini"

func generate(t *testing.T, cfg gollmiver.Config) (*gollmiver.ImageResponse, error) {
	t.Helper()
	cfg.Driver, cfg.Model = "openai", imageModel
	g, err := gollmiver.NewImageGenerator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return g.GenerateImage(context.Background(), gollmiver.ImageRequest{
		Prompt: "A single red circle on a white background, flat.", Size: "1024x1024", Quality: "low", Format: "jpeg",
		Extra: map[string]any{"output_compression": 20},
	})
}

func TestRecordImage(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	r, err := generate(t, gollmiver.Config{APIKey: record.Key(t, "OPENAI_API_KEY"), HTTPClient: record.Client(t, "testdata/recorded/image.json")})
	if err != nil || len(r.Images) != 1 || len(r.Images[0].Data) == 0 {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestRecordedImage(t *testing.T) {
	body, url := captureFile(t, "testdata/recorded/image.json")
	r, err := generate(t, gollmiver.Config{BaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	img := r.Images[0]
	if img.MediaType != "image/jpeg" || !bytes.HasPrefix(img.Data, []byte{0xFF, 0xD8}) {
		t.Errorf("image %q, %d bytes, starts % x", img.MediaType, len(img.Data), img.Data[:min(4, len(img.Data))])
	}
	if (*body)["quality"] != "low" || (*body)["output_format"] != "jpeg" || (*body)["n"] != nil {
		t.Errorf("body = %v", *body)
	}
}
