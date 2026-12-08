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
	if q.Instructions != "Classify the kind of work the next piece of this task needs." {
		t.Errorf("instructions = %q", q.Instructions)
	}
	want := map[string]string{ // word for word: changing a description changes the experiment
		"follow": "The next step is already decided: follow a plan, make a small or repetitive edit, run a command, read files.",
		"build":  "Normal coding: we know what to do, but how takes some thought: write a function, fix a bug whose cause is visible.",
		"think":  "The what or the why is unclear: plan or design, debug an unknown cause, review, weigh trade-offs, or the last step failed in a way that shows the approach is wrong.",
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
