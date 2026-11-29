package systemone_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/conformance"
	_ "github.com/agnisys/gollmiver/provider/systemone"
)

// Fixtures follow litellm's documentation of System One; not recorded.

func questions() []gollmiver.Question {
	return []gollmiver.Question{
		{Kind: gollmiver.QuestionPredicate, Name: "is_complaint", Instructions: "The customer is complaining."},
		{Kind: gollmiver.QuestionChoice, Name: "department", Choices: []gollmiver.Choice{
			{Value: "billing", Description: "Payments."}, {Value: "shipping"}, {Value: "other"},
		}},
		{Kind: gollmiver.QuestionScore, Name: "urgency", Levels: []gollmiver.Level{{Label: "low"}, {Label: "medium"}, {Label: "high", Description: "Needs action today."}}},
		{Kind: gollmiver.QuestionPredicate, Name: "dropped"},
	}
}

func TestDecide(t *testing.T) {
	c := conformance.NewCapture(t, "testdata/answers.json")
	d, err := gollmiver.NewDecider(gollmiver.Config{Driver: "systemone", Model: "jev", APIKey: "k", HTTPClient: c.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.Decide(context.Background(), gollmiver.DecideRequest{
		Input:     []gollmiver.Part{gollmiver.TextPart{Text: "Charged twice!"}},
		Questions: questions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Request.URL.String() != "https://api.typesafe.ai/v1/systemone" || c.Request.Header.Get("Authorization") != "Bearer k" {
		t.Errorf("request %s %v", c.Request.URL, c.Request.Header)
	}
	var body map[string]any
	_ = json.Unmarshal(c.Body, &body)
	qs := body["questions"].(map[string]any)
	if body["state"] != "Charged twice!" || qs["is_complaint"].(map[string]any)["type"] != "noul" ||
		qs["department"].(map[string]any)["criteria"].(map[string]any)["billing"] != "Payments." ||
		qs["urgency"].(map[string]any)["criteria"].([]any)[2] != "Needs action today." {
		t.Errorf("body = %v", body)
	}

	a := r.Answers
	if len(a) != 4 || a[0].Probability != 0.99 || a[1].Choice != "billing" || *a[1].Confidence != 0.91 || a[1].Probabilities[0].Value != "billing" {
		t.Fatalf("answers = %+v", a)
	}
	if a[2].Score != 1.4 || len(a[2].Probabilities) != 3 || a[2].Probabilities[2].Value != "high" || a[2].Probabilities[2].Level != 2 {
		t.Errorf("score = %+v", a[2])
	}
	if !a[3].Refused || a[1].Scale != "systemone/jev-1.13.0" {
		t.Errorf("dropped %+v, scale %q", a[3], a[1].Scale)
	}
}

func TestDataState(t *testing.T) {
	c := conformance.NewCapture(t, "testdata/answers.json")
	d, _ := gollmiver.NewDecider(gollmiver.Config{Driver: "systemone", BaseURL: "http://laya.local:8080/v1/", Model: "laya/english", HTTPClient: c.Client()})
	if _, err := d.Decide(context.Background(), gollmiver.DecideRequest{Data: map[string]any{"order": 7}, Questions: questions()[:1]}); err != nil {
		t.Fatal(err)
	}
	if c.Request.URL.String() != "http://laya.local:8080/v1/systemone" || c.Request.Header.Get("Authorization") != "" {
		t.Errorf("request %s %v", c.Request.URL, c.Request.Header)
	}
	_, err := d.Decide(context.Background(), gollmiver.DecideRequest{
		Input: []gollmiver.Part{gollmiver.TextPart{Text: "x"}}, Data: 1, Questions: questions()[:1],
	})
	if !errors.Is(err, gollmiver.ErrUnsupported) {
		t.Errorf("text and data: err = %v", err)
	}
}
