package openai_test

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
)

const (
	ttsModel        = "gpt-4o-mini-tts"
	transcribeModel = "gpt-4o-mini-transcribe"
	phrase          = "Hello from gollmiver."
)

// TestRecordAudio speaks a phrase, then transcribes the recording.
func TestRecordAudio(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	key := record.Key(t, "OPENAI_API_KEY")
	sp, _ := gollmiver.NewSpeaker(gollmiver.Config{Driver: "openai", Model: ttsModel, APIKey: key, HTTPClient: record.Client(t, "testdata/recorded/speech.mp3")})
	s, err := sp.Speak(context.Background(), gollmiver.SpeechRequest{Input: phrase, Voice: "alloy", Format: "mp3"})
	if err != nil || len(s.Audio) == 0 {
		t.Fatalf("speak: %v", err)
	}
	tr, _ := gollmiver.NewTranscriber(gollmiver.Config{Driver: "openai", Model: transcribeModel, APIKey: key, HTTPClient: record.Client(t, "testdata/recorded/transcription.json")})
	r, err := tr.Transcribe(context.Background(), gollmiver.TranscriptionRequest{Audio: s.Audio, Filename: "hello.mp3", Language: "en"})
	if err != nil || !strings.Contains(strings.ToLower(r.Text), "hello") {
		t.Fatalf("transcribe: %+v %v", r, err)
	}
}

func TestRecordedSpeech(t *testing.T) {
	body, url := captureFile(t, "testdata/recorded/speech.mp3")
	sp, _ := gollmiver.NewSpeaker(gollmiver.Config{Driver: "openai", Model: ttsModel, BaseURL: url})
	s, err := sp.Speak(context.Background(), gollmiver.SpeechRequest{Input: phrase, Voice: "alloy", Format: "mp3"})
	if err != nil || s.MediaType != "audio/mpeg" || len(s.Audio) < 1000 {
		t.Fatalf("speech %q %d bytes, err %v", s.MediaType, len(s.Audio), err)
	}
	if (*body)["voice"] != "alloy" || (*body)["response_format"] != "mp3" || (*body)["speed"] != nil {
		t.Errorf("body = %v", *body)
	}
}

func TestRecordedTranscription(t *testing.T) {
	reply, _ := os.ReadFile("testdata/recorded/transcription.json")
	audio, _ := os.ReadFile("testdata/recorded/speech.mp3")
	var fields map[string]string
	var fileLen int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		fields = map[string]string{}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FormName() == "file" {
				fileLen = len(b)
			} else {
				fields[p.FormName()] = string(b)
			}
		}
		_, _ = w.Write(reply)
	}))
	defer ts.Close()
	tr, _ := gollmiver.NewTranscriber(gollmiver.Config{Driver: "openai", Model: transcribeModel, BaseURL: ts.URL})
	r, err := tr.Transcribe(context.Background(), gollmiver.TranscriptionRequest{Audio: audio, Filename: "hello.mp3", Language: "en"})
	if err != nil || !strings.Contains(strings.ToLower(r.Text), "hello") {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if fields["model"] != transcribeModel || fields["language"] != "en" || fileLen != len(audio) {
		t.Errorf("fields %v, file %d bytes", fields, fileLen)
	}
	if !strings.Contains(r.Wire.Sent["file"].(string), "hello.mp3") {
		t.Errorf("sent = %v", r.Wire.Sent)
	}
}
