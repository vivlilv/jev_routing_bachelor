// writing code by hands...i feel slow already...
// 1. connect jev somehow
// 2. give it options - easy, mid complex with descriptions of task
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

const (
	jevEndpoint         = "https://api.typesafe.ai/v1/systemone"
	defaultModel        = "deepseek/deepseek-v4-flash"
	confidenceThreshold = 0.85
)

var modelByTier = map[string]string{
	"easy":    "deepseek/deepseek-v4.1-flash",
	"mid":     "openai/gpt-6-luna-pro",
	"complex": "openai/gpt-6.2-sol-pro",
}

var jevClient = &http.Client{Timeout: 10 * time.Second}

type jevAnswer struct {
	Choice     string  `json:"choice"`
	Confidence float64 `json:"confidence"`
}

func classifyTask(ctx context.Context, apiKey, task string) (jevAnswer, error) {
	payload := map[string]any{
		"model": "jev-latest",
		"state": task,
		"questions": map[string]any{
			"task_tier": map[string]any{
				"type":         "choice",
				"instructions": "Classify the implementation difficulty of this task.",
				"criteria": map[string]string{
					"easy":    "One small, well-scoped task with a straightforward approach.",
					"mid":     "A few related changes or moderate reasoning; boundaries are mostly clear.",
					"complex": "Broad or ambiguous work, interacting components, or substantial trade-offs.",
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

// Why a model was picked; written to the request log's "rule" field.
const (
	ruleTier            = "tier"
	ruleLowConfidence   = "low_confidence_fallback"
	ruleUnknownTier     = "unknown_tier"
	ruleReuseOnToolCall = "reuse_on_tool_call"
	ruleReuseSticky     = "reuse_sticky"
)

// selectModel picks the model for a JEV answer.
func selectModel(answer jevAnswer) string {
	model, _ := selectModelRule(answer)
	return model
}

// selectModelRule is selectModel plus the reason. A Go function can return
// several values; callers that don't need one assign it to _ (as above).
func selectModelRule(answer jevAnswer) (model, rule string) {
	if answer.Confidence < confidenceThreshold {
		return defaultModel, ruleLowConfidence
	}
	model, ok := modelByTier[answer.Choice]
	if !ok {
		return defaultModel, ruleUnknownTier // unknown tier also falls back
	}
	return model, ruleTier
}
