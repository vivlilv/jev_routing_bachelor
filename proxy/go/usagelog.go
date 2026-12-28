package main

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"strings"
	"sync"
)

// logRecord is one line of the JSON Lines request log.
//
// Pointer fields (*int, *float64, *string) are how Go says "maybe absent":
// a nil pointer marshals to JSON null, while a pointer to 0 marshals to 0.
// A plain int would force "missing" and "zero" to look the same, which would
// hide "provider didn't report cached_tokens" behind "cache miss".
// No field uses omitempty, so every key is always present in the line.
type logRecord struct {
	Ts               string   `json:"ts"`
	SessionID        string   `json:"session_id"`
	Turn             int      `json:"turn"`
	LastRole         string   `json:"last_role"`
	Model            string   `json:"model"`
	Status           *int     `json:"status"` // nil when the upstream never answered
	GenerationID     *string  `json:"generation_id"`
	PromptTokens     *int     `json:"prompt_tokens"`
	CachedTokens     *int     `json:"cached_tokens"`
	CacheWriteTokens *int     `json:"cache_write_tokens"`
	CompletionTokens *int     `json:"completion_tokens"`
	Cost             *float64 `json:"cost"` // unit unresolved: see README "Request logging"
	LatencyMs        int64    `json:"latency_ms"`
	UpstreamRetries  int      `json:"upstream_retries"` // attempts after a temporary in-flight credit rejection

	// Routing decision. The jev_* fields are null when JEV was not called.
	JevState           *string  `json:"jev_state"` // the whole dossier JEV saw
	JevStateFullLength *int     `json:"jev_state_full_length"`
	JevChoice          *string  `json:"jev_choice"`
	JevConfidence      *float64 `json:"jev_confidence"`
	JevLatencyMs       *int64   `json:"jev_latency_ms"`
	// a nil map is written as null
	JevProbabilities map[string]float64 `json:"jev_probabilities"`
	Rule             string             `json:"rule"`
	Switched         bool               `json:"switched"`
	TurnsSinceSwitch *int               `json:"turns_since_switch"`
	EffortIntent     *string            `json:"effort_intent"` // always null: no rule sets an effort yet
	// why JEV was asked; null when it was not
	Trigger *string `json:"trigger"`
	// On a user message JEV is asked twice. The jev_* fields above stay the
	// dossier call; these are the call that saw only the message (null on other triggers).
	JevSource               *string            `json:"jev_source"` // message | dossier
	JevMessageChoice        *string            `json:"jev_message_choice"`
	JevMessageProbabilities map[string]float64 `json:"jev_message_probabilities"`
	JevMessageWords         *int               `json:"jev_message_words"`

	// Conversation context, set on every line; null when there is no text.
	TaskGoal     *string `json:"task_goal"`     // first user message of the session
	UserMessage  *string `json:"user_message"`  // latest user message
	LastResponse *string `json:"last_response"` // assistant text before it, head and tail
}

// truncateChars returns the first max characters of s and s's full length in
// characters. Go strings are bytes; converting to []rune gives one element per
// character, so cutting there can't split a multi-byte UTF-8 character.
func truncateChars(s string, max int) (string, int) {
	r := []rune(s)
	if len(r) <= max {
		return s, len(r)
	}
	return string(r[:max]), len(r)
}

// The parts of an OpenRouter chat-completions response (or one SSE chunk) we read.
type usageResponse struct {
	ID    *string      `json:"id"`
	Usage *usageObject `json:"usage"`
}

type usageObject struct {
	PromptTokens        *int     `json:"prompt_tokens"`
	CompletionTokens    *int     `json:"completion_tokens"`
	Cost                *float64 `json:"cost"`
	PromptTokensDetails *struct {
		CachedTokens     *int `json:"cached_tokens"`
		CacheWriteTokens *int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
}

// applyResponse fills the id and usage fields of rec from the captured upstream
// body. Anything it cannot find stays nil (JSON null).
func applyResponse(rec *logRecord, body []byte, contentType string) {
	var found usageResponse
	if strings.Contains(contentType, "text/event-stream") {
		found = scanSSE(string(body))
	} else if err := json.Unmarshal(body, &found); err != nil {
		return // not JSON (e.g. an HTML error page): leave everything null
	}
	rec.GenerationID = found.ID
	if u := found.Usage; u != nil {
		rec.PromptTokens = u.PromptTokens
		rec.CompletionTokens = u.CompletionTokens
		rec.Cost = u.Cost
		if d := u.PromptTokensDetails; d != nil {
			rec.CachedTokens = d.CachedTokens
			rec.CacheWriteTokens = d.CacheWriteTokens
		}
	}
}

// scanSSE walks an SSE stream ("data: {json}" lines, ending "data: [DONE]").
// It keeps the first id seen and the LAST chunk that has a usage object, so it
// does not depend on the usage chunk being final or having empty choices
// (the OpenRouter docs don't say which chunk carries usage).
func scanSSE(stream string) usageResponse {
	var out usageResponse
	for _, line := range strings.Split(stream, "\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:")
		if !ok {
			continue // comments (": OPENROUTER PROCESSING"), blank lines, event: lines
		}
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk usageResponse
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if out.ID == nil && chunk.ID != nil {
			out.ID = chunk.ID
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
	}
	return out
}

// requestLogger appends JSON Lines to a file. Handlers run in many goroutines,
// so writes are serialized with a mutex and each line goes out in ONE Write call.
type requestLogger struct {
	mu   sync.Mutex
	w    io.Writer
	path string
}

func openRequestLog(path string) (*requestLogger, error) {
	// O_APPEND: every write goes to the end, so restarts extend the file.
	// 0600: only the owner can read it (it holds per-session usage data).
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &requestLogger{w: f, path: path}, nil
}

// write is safe to call on a nil *requestLogger (logging disabled).
func (l *requestLogger) write(rec logRecord) {
	if l == nil {
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		log.Printf("marshal request log: %v", err)
		return
	}
	line = append(line, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.w.Write(line); err != nil {
		log.Printf("write request log: %v", err)
	}
}
