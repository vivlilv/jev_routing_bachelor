// writing code by hands...i feel slow already...
// 1. connect jev somehow
// 2. give it options - follow, build, think with descriptions of the work
// 3. let it classify and retrieve answers.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const jevEndpoint = "https://api.typesafe.ai/v1/systemone"

// The labels JEV chooses between. They name the kind of work, not a model, so
// swapping a model doesn't change the question.
const (
	tierFollow = "follow"
	tierBuild  = "build" // the baseline and the default
	tierThink  = "think"
)

// All three IDs were found in OpenRouter's public models list on 2026-12-08
// (https://openrouter.ai/api/v1/models).
var modelByTier = map[string]string{
	tierFollow: "openai/gpt-6-luna-pro",  // Luna
	tierBuild:  "openai/gpt-6.1-terra",   // Terra
	tierThink:  "openai/gpt-6.2-sol-pro", // Sol
}

var jevClient = &http.Client{Timeout: 10 * time.Second}

type jevAnswer struct {
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"` // label -> probability
}

// topProbability is the highest probability JEV gave any label, 0 if it sent none.
// (A "method": written as answer.topProbability().)
func (a jevAnswer) topProbability() float64 {
	top := 0.0
	for _, p := range a.Probabilities { // map order is random, the maximum isn't
		top = max(top, p)
	}
	return top
}

func classifyTask(ctx context.Context, apiKey, task string) (jevAnswer, error) {
	payload := map[string]any{
		"model": "jev-latest",
		"state": task,
		"questions": map[string]any{
			"task_tier": map[string]any{
				"type":         "choice",
				"instructions": "Classify how much judgement the next piece of work needs.",
				"criteria": map[string]string{
					tierFollow: "The next step is already clear and needs little judgement: carry out a plan or instruction that was already agreed, make a small or repetitive change, look something up, read or list things, run a command, report what was found.",
					tierBuild:  "The goal is clear and the work needs real thought, but it stays contained: create or change something of small to medium size, find and fix a problem in a limited area, make a short plan or compare a few options, review or summarize a limited piece of work.",
					tierThink:  "The work is open-ended, large or risky: the goal or the cause is still unclear after looking, the work spans many parts or sets the direction for later work, a wrong answer would be costly or hard to undo, or earlier attempts failed in a way that shows the approach is wrong.",
				},
			},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return jevAnswer{}, fmt.Errorf("encode Jev request: %w", err)
	}

	// building the OUTbound request
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, jevEndpoint, bytes.NewReader(body))
	if err != nil {
		return jevAnswer{}, fmt.Errorf("create Jev request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := jevClient.Do(req)
	if err != nil {
		return jevAnswer{}, fmt.Errorf("send Jev request: %w", err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return jevAnswer{}, fmt.Errorf("read Jev response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return jevAnswer{}, fmt.Errorf("Jev returned %s: %s", resp.Status, responseBody)
	}

	var result struct {
		Answers map[string]jevAnswer `json:"answers"`
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return jevAnswer{}, fmt.Errorf("decode Jev response: %w", err)
	}
	answer, ok := result.Answers["task_tier"]
	if !ok {
		return jevAnswer{}, fmt.Errorf("Jev response is missing task_tier")
	}

	return answer, nil
}
