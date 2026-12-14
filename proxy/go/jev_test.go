package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// roundTripFunc lets a plain function act as the HTTP transport, so this test
// sees the request classifyTask builds without any network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClassifyTaskQuestionAndProbabilities(t *testing.T) {
	var sent struct {
		State     string `json:"state"`
		Questions map[string]struct {
			Instructions string            `json:"instructions"`
			Criteria     map[string]string `json:"criteria"`
		} `json:"questions"`
	}
	old := jevClient.Transport
	t.Cleanup(func() { jevClient.Transport = old })
	jevClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		reply := `{"answers":{"task_tier":{"choice":"build","confidence":0.4,"probabilities":{"follow":0.2,"build":0.6,"think":0.2}}}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})

	answer, err := classifyTask(context.Background(), "fake-key", "the state")
	if err != nil {
		t.Fatal(err)
	}
	q := sent.Questions["task_tier"]
	if q.Instructions != "Classify how much judgement the next piece of work needs." {
		t.Errorf("instructions = %q", q.Instructions)
	}
	want := map[string]string{ // word for word: changing a description changes the experiment
		"follow": "The next step is already clear and needs little judgement: carry out a plan or instruction that was already agreed, make a small or repetitive change, look something up, read or list things, run a command, report what was found.",
		"build":  "The goal is clear and the work needs real thought, but it stays contained: create or change something of small to medium size, find and fix a problem in a limited area, make a short plan or compare a few options, review or summarize a limited piece of work.",
		"think":  "The work is open-ended, large or risky: the goal or the cause is still unclear after looking, the work spans many parts or sets the direction for later work, a wrong answer would be costly or hard to undo, or earlier attempts failed in a way that shows the approach is wrong.",
	}
	if !reflect.DeepEqual(q.Criteria, want) || sent.State != "the state" {
		t.Errorf("criteria = %q, state = %q", q.Criteria, sent.State)
	}
	if answer.Choice != "build" || answer.Probabilities["follow"] != 0.2 || answer.topProbability() != 0.6 {
		t.Errorf("answer = %+v, top = %v", answer, answer.topProbability())
	}
	if (jevAnswer{}).topProbability() != 0 {
		t.Error("no probabilities should give 0")
	}
}

func TestLogJevProbabilities(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansThink)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsToolTurn))
	lines := logLines(t, p)
	if got := lines[0]["jev_probabilities"]; !reflect.DeepEqual(got, map[string]any{"think": 0.99}) {
		t.Errorf("jev_probabilities = %v", got)
	}
	if got, ok := lines[1]["jev_probabilities"]; !ok || got != nil {
		t.Errorf("reuse line: jev_probabilities = %v (present=%v), want null", got, ok)
	}
}
