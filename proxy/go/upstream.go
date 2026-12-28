package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func capOutputTokens(payload map[string]json.RawMessage, cap int) {
	value := json.RawMessage(strconv.Itoa(cap))
	hasLimit := false
	for _, field := range []string{"max_completion_tokens", "max_tokens"} {
		raw, ok := payload[field]
		if !ok {
			continue
		}
		hasLimit = true
		var limit *int
		if json.Unmarshal(raw, &limit) == nil && (limit == nil || *limit > cap) {
			payload[field] = value
		}
	}
	if !hasLimit {
		payload["max_completion_tokens"] = value
	}
}

const (
	maxCreditRetries  = 3
	creditRetryWindow = 4 * time.Minute
)

// Retry the same upstream request. A rejected request never reaches a model, and
// the retry stays inside the same Pi turn and reuses the same routing decision.
func (p *proxy) sendUpstream(req *http.Request) (*http.Response, int, error) {
	deadline := time.Now().Add(creditRetryWindow)
	for retries := 0; ; retries++ {
		resp, err := p.client.Do(req)
		if err != nil || !p.retryCreditHold || retries == maxCreditRetries || resp.StatusCode != http.StatusPaymentRequired {
			return resp, retries, err
		}
		if !isCreditHold(resp) {
			return resp, retries, nil
		}
		delay := creditRetryDelay(resp.Header.Get("Retry-After"), time.Now())
		if delay > time.Until(deadline) {
			return resp, retries, nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return resp, retries, nil
		case <-timer.C:
		}
		if req.Context().Err() != nil {
			return resp, retries, nil
		}
		body, err := req.GetBody() // requests are built from bytes.NewReader
		if err != nil {
			return resp, retries, nil
		}
		resp.Body.Close()
		req = req.Clone(req.Context())
		req.Body = body
	}
}

// Peek at the error without consuming any bytes Pi should see if it is relayed.
func isCreditHold(resp *http.Response) bool {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
	if err != nil {
		return false
	}
	var envelope struct {
		Error struct {
			Metadata struct {
				Reason string `json:"reason"`
			} `json:"metadata"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &envelope) == nil && envelope.Error.Metadata.Reason == "in_flight_budget_exhausted"
}

func creditRetryDelay(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil {
		if seconds > uint64(creditRetryWindow/time.Second) {
			return creditRetryWindow + time.Second
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(header); err == nil {
		return max(0, date.Sub(now))
	}
	return 2 * time.Second
}
