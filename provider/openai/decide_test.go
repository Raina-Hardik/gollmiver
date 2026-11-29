package openai_test

import (
	"context"
	"errors"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/record"
)

const decideModel = "gpt-6-luna"

func ticket() gollmiver.DecideRequest {
	return gollmiver.DecideRequest{
		Input: []gollmiver.Part{gollmiver.TextPart{Text: "I was charged twice for my order and nobody answers my emails. This is unacceptable."}},
		Data:  map[string]any{"customer_tier": "gold", "previous_tickets": 3},
		Questions: []gollmiver.Question{
			{Kind: gollmiver.QuestionPredicate, Name: "is_complaint", Instructions: "The customer is complaining."},
			{Kind: gollmiver.QuestionChoice, Name: "department", Instructions: "Which department should handle this?", Choices: []gollmiver.Choice{
				{Value: "billing", Description: "Payments, invoices and refunds."},
				{Value: "shipping", Description: "Delivery and tracking."},
				{Value: "other", Description: "Anything else."},
			}},
			{Kind: gollmiver.QuestionScore, Name: "urgency", Instructions: "How urgent is this?", Levels: []gollmiver.Level{
				{Label: "low"}, {Label: "medium"}, {Label: "high"},
			}},
		},
	}
}

func decide(t *testing.T, cfg gollmiver.Config) (*gollmiver.DecideResponse, error) {
	t.Helper()
	cfg.Driver, cfg.Model = "openai", decideModel
	d, err := gollmiver.NewDecider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d.Decide(context.Background(), ticket())
}

func checkTicket(t *testing.T, r *gollmiver.DecideResponse, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Answers) != 3 {
		t.Fatalf("answers = %+v", r.Answers)
	}
	pred, choice, score := r.Answers[0], r.Answers[1], r.Answers[2]
	if pred.Name != "is_complaint" || pred.Probability < 0.5 {
		t.Errorf("predicate = %+v", pred)
	}
	if choice.Choice != "billing" || len(choice.Probabilities) != 3 || choice.Confidence == nil || choice.Scale != "openai/"+r.Model {
		t.Errorf("choice = %+v", choice)
	}
	if score.Score <= 0 || score.Score > 2 || len(score.Probabilities) != 3 || score.Probabilities[2].Value != "high" || score.Probabilities[2].Level != 2 {
		t.Errorf("score = %+v", score)
	}
	if r.Usage.InputTokens == 0 {
		t.Errorf("usage = %+v", r.Usage)
	}
}

func TestRecordDecide(t *testing.T) {
	if !record.Enabled() {
		t.Skip("set GOLLMIVER_RECORD=1 to record")
	}
	r, err := decide(t, gollmiver.Config{APIKey: record.Key(t, "OPENAI_API_KEY"), HTTPClient: record.Client(t, "testdata/recorded/decide.json")})
	checkTicket(t, r, err)
}

func TestRecordedDecide(t *testing.T) {
	body, url := captureFile(t, "testdata/recorded/decide.json")
	r, err := decide(t, gollmiver.Config{BaseURL: url})
	checkTicket(t, r, err)
	qs := (*body)["questions"].([]any)
	if q := qs[1].(map[string]any); len(q["choices"].([]any)) != 3 || q["type"] != "choice" {
		t.Errorf("choice question = %v", q)
	}
	content := (*body)["input"].([]any)[0].(map[string]any)["content"].([]any)
	if content[1].(map[string]any)["type"] != "input_json" {
		t.Errorf("content = %v", content)
	}
}

func TestDecideNeedsInput(t *testing.T) {
	d, _ := gollmiver.NewDecider(gollmiver.Config{Driver: "openai", Model: decideModel})
	_, err := d.Decide(context.Background(), gollmiver.DecideRequest{Questions: ticket().Questions})
	if !errors.Is(err, gollmiver.ErrMissingParam) {
		t.Errorf("err = %v", err)
	}
}
