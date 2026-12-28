package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCapOutputTokens(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{}`, `{"max_completion_tokens":16384}`},
		{`{"max_completion_tokens":128000,"stream":true}`, `{"max_completion_tokens":16384,"stream":true}`},
		{`{"max_tokens":4096}`, `{"max_tokens":4096}`},
		{`{"max_completion_tokens":null,"max_tokens":32768}`, `{"max_completion_tokens":16384,"max_tokens":16384}`},
		{`{"max_tokens":"invalid"}`, `{"max_tokens":"invalid"}`},
	} {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.input), &payload); err != nil {
			t.Fatal(err)
		}
		capOutputTokens(payload, 16384)
		got, err := json.Marshal(payload)
		if err != nil || string(got) != tc.want {
			t.Errorf("cap %s = %s (%v), want %s", tc.input, got, err, tc.want)
		}
	}
}

func TestCreditHoldRetry(t *testing.T) {
	const held = `{"error":{"metadata":{"reason":"in_flight_budget_exhausted"}}}`
	const noCredits = `{"error":{"metadata":{"reason":"weight_exceeds_budget"}}}`
	const success = `{"id":"ok","usage":{"cost":0.001}}`
	for _, tc := range []struct {
		name        string
		rejection   string
		retryAfter  string
		successAt   int
		wantStatus  int
		wantRetries int
	}{
		{"recover", held, "0", 2, 200, 1},
		{"persistent hold", held, "0", 0, 402, maxCreditRetries},
		{"other 402", noCredits, "0", 0, 402, 0},
		{"hold exceeds window", held, "900", 0, 402, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requestLog bytes.Buffer
			jev := &fakeClassifier{answers: []jevAnswer{ansThink}}
			var requests [][]byte
			p := &proxy{
				mode:            modeAdaptive,
				store:           newSessionStore(),
				classify:        jev.classify,
				upstream:        "https://example.test/chat/completions",
				outputCap:       16384,
				retryCreditHold: true,
				logger:          &requestLogger{w: &requestLog},
				client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					defer r.Body.Close()
					body, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					if got := r.Header.Get("X-Session-Id"); got != "retry-session" {
						t.Errorf("session header = %q", got)
					}
					requests = append(requests, body)
					header := http.Header{"Content-Type": {"application/json"}}
					response := &http.Response{StatusCode: 402, Header: header, Body: io.NopCloser(strings.NewReader(tc.rejection))}
					header.Set("Retry-After", tc.retryAfter)
					if len(requests) == tc.successAt {
						response.StatusCode = 200
						response.Body = io.NopCloser(strings.NewReader(success))
						header.Del("Retry-After")
					}
					return response, nil
				})},
			}
			input := `{"model":"placeholder","max_completion_tokens":128000,"messages":` + msgsFirst + `}`
			rec := send(t, p, "retry-session", input)
			if rec.Code != tc.wantStatus || len(requests) != 1+tc.wantRetries || jev.calls() != 1 {
				t.Fatalf("status %d, attempts %d, JEV calls %d", rec.Code, len(requests), jev.calls())
			}
			for _, request := range requests {
				if !bytes.Equal(request, requests[0]) || !bytes.Contains(request, []byte(`"max_completion_tokens":16384`)) {
					t.Errorf("retry did not preserve the capped request")
				}
			}
			var line logRecord
			if err := json.Unmarshal(requestLog.Bytes(), &line); err != nil || line.Turn != 1 || line.UpstreamRetries != tc.wantRetries {
				t.Errorf("expected one log record for turn 1, with %d retries (%v): %s", tc.wantRetries, err, requestLog.String())
			}
			if tc.wantStatus == 402 && (rec.Body.String() != tc.rejection || rec.Header().Get("Retry-After") != tc.retryAfter) {
				t.Errorf("unresolved 402 was not relayed unchanged")
			}
		})
	}
}

func TestCreditRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Duration{
		"120": 2 * time.Minute,
		now.Add(30 * time.Second).Format(http.TimeFormat): 30 * time.Second,
		"": 2 * time.Second,
	} {
		if got := creditRetryDelay(header, now); got != want {
			t.Errorf("delay for %q = %s, want %s", header, got, want)
		}
	}
}
