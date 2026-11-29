package gollmiver

import "context"

// Speaker turns text into speech. Drivers implement it; get one with
// NewSpeaker or a driver's own constructor.
type Speaker interface {
	Name() string

	// Speak returns the audio. On failure the error is an *Error carrying
	// the Wire report.
	Speak(ctx context.Context, req SpeechRequest) (*SpeechResponse, error)
}

// SpeechRequest asks for speech. Optional fields are sent only when set.
type SpeechRequest struct {
	// Model overrides Config.Model when set.
	Model string
	Input string
	Voice string

	// Format is the audio format, e.g. "mp3", "wav", "opus".
	Format string

	Speed *float64

	// Instructions steer the delivery, for models that take them.
	Instructions string

	// Extra holds provider-specific body fields, merged in last.
	Extra map[string]any
}

// SpeechResponse holds generated audio.
type SpeechResponse struct {
	Audio     []byte
	MediaType string
	Wire      Wire
}

// Transcriber turns speech into text. Drivers implement it; get one with
// NewTranscriber or a driver's own constructor.
type Transcriber interface {
	Name() string

	// Transcribe returns the text. On failure the error is an *Error
	// carrying the Wire report.
	Transcribe(ctx context.Context, req TranscriptionRequest) (*Transcription, error)
}

// TranscriptionRequest asks for a transcription. Optional fields are sent
// only when set.
type TranscriptionRequest struct {
	// Model overrides Config.Model when set.
	Model string
	Audio []byte

	// Filename tells the provider the format, e.g. "clip.mp3".
	Filename string

	// Language is the spoken language as ISO-639-1, e.g. "en".
	Language string

	// Prompt gives context, such as spellings of names.
	Prompt string

	// Extra holds provider-specific form fields.
	Extra map[string]string
}

// Transcription is transcribed text.
type Transcription struct {
	Text  string
	Usage Usage
	Wire  Wire
}

// SpeakerFactory builds a Speaker from a Config.
type SpeakerFactory func(Config) (Speaker, error)

// TranscriberFactory builds a Transcriber from a Config.
type TranscriberFactory func(Config) (Transcriber, error)

var (
	speakers     = newRegistry[SpeakerFactory]("speaker")
	transcribers = newRegistry[TranscriberFactory]("transcriber")
)

// RegisterSpeaker makes a speech driver available to NewSpeaker.
func RegisterSpeaker(name string, f SpeakerFactory) {
	if f == nil {
		panic("gollmiver: RegisterSpeaker " + name + " with nil factory")
	}
	speakers.register(name, f)
}

// RegisterTranscriber makes a transcription driver available to
// NewTranscriber.
func RegisterTranscriber(name string, f TranscriberFactory) {
	if f == nil {
		panic("gollmiver: RegisterTranscriber " + name + " with nil factory")
	}
	transcribers.register(name, f)
}

// NewSpeaker builds a Speaker with the driver named in cfg.Driver.
func NewSpeaker(cfg Config) (Speaker, error) {
	f, err := lookup(speakers, &cfg, "speech")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// NewTranscriber builds a Transcriber with the driver named in cfg.Driver.
func NewTranscriber(cfg Config) (Transcriber, error) {
	f, err := lookup(transcribers, &cfg, "transcription")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// Speakers returns the registered speech driver names, sorted.
func Speakers() []string { return speakers.names() }

// Transcribers returns the registered transcription driver names, sorted.
func Transcribers() []string { return transcribers.names() }
