package gollmiver

import "context"

// Decider answers typed questions about an input: yes/no, pick one of a
// fixed set, or place on a scale. Decision APIs return probabilities
// instead of generated text. Get one with NewDecider or a driver's own
// constructor.
type Decider interface {
	Name() string

	// Decide answers every question, in question order. On failure the
	// error is an *Error carrying the Wire report.
	Decide(ctx context.Context, req DecideRequest) (*DecideResponse, error)
}

// DecideRequest asks questions about an input.
type DecideRequest struct {
	// Model overrides Config.Model when set.
	Model string

	// Input is what the questions are about: text and images.
	Input []Part

	// Data is structured input (an object or array), sent as JSON.
	Data any

	Questions []Question

	// Extra holds provider-specific body fields, merged in last.
	Extra map[string]any
}

// QuestionKind is the kind of answer a question wants.
type QuestionKind string

const (
	// QuestionPredicate asks whether a statement is true.
	QuestionPredicate QuestionKind = "predicate"

	// QuestionChoice picks one of Choices.
	QuestionChoice QuestionKind = "choice"

	// QuestionScore places the input on Levels, lowest first.
	QuestionScore QuestionKind = "score"
)

// Question is one typed question.
type Question struct {
	Kind QuestionKind

	// Name identifies the question and its answer. Names must be unique
	// within a request.
	Name string

	Instructions string

	// Choices, for QuestionChoice.
	Choices []Choice

	// Levels, for QuestionScore, lowest first.
	Levels []Level
}

// Choice is one option of a choice question.
type Choice struct {
	Value       string
	Description string
}

// Level is one step of a score question.
type Level struct {
	Label       string
	Description string
}

// DecideResponse holds answers in question order.
type DecideResponse struct {
	Answers []Answer
	Model   string
	Usage   Usage
	Wire    Wire
}

// Answer is the answer to one question.
type Answer struct {
	Name string
	Kind QuestionKind

	// Refused is set when the provider declined or dropped the question;
	// the other fields are then empty.
	Refused bool

	// Probability is the estimated probability the statement is true, for
	// predicates.
	Probability float64

	// Choice is the chosen value, for choice questions.
	Choice string

	// Score is the expected level index (0 is the lowest level), for
	// score questions. It can fall between levels.
	Score float64

	// Probabilities is the distribution over choices or levels.
	Probabilities []Outcome

	// Confidence is the provider's own confidence, if it reports one. It
	// is never normalized: compare it only within the same Scale.
	Confidence *float64

	// Scale names whose confidence this is: "driver/model".
	Scale string
}

// Outcome is one choice's or level's probability.
type Outcome struct {
	Value       string // the choice value, or the level label
	Level       int    // the level index, for score questions
	Probability float64
}

// DeciderFactory builds a Decider from a Config.
type DeciderFactory func(Config) (Decider, error)

var deciders = newRegistry[DeciderFactory]("decider")

// RegisterDecider makes a decision driver available to NewDecider.
func RegisterDecider(name string, f DeciderFactory) {
	if f == nil {
		panic("gollmiver: RegisterDecider " + name + " with nil factory")
	}
	deciders.register(name, f)
}

// NewDecider builds a Decider with the driver named in cfg.Driver.
func NewDecider(cfg Config) (Decider, error) {
	f, err := lookup(deciders, &cfg, "decisions")
	if err != nil {
		return nil, err
	}
	return f(cfg)
}

// Deciders returns the registered decision driver names, sorted.
func Deciders() []string { return deciders.names() }
