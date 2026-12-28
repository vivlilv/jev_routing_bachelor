package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// ---------- fakes ----------

// fakeClassifier stands in for JEV. It returns answers in order (repeating the
// last one), records every task it was asked about, and can be told to fail.
type fakeClassifier struct {
	mu      sync.Mutex // handler calls may come from many goroutines
	answers []jevAnswer
	err     error
	tasks   []string
}

func (f *fakeClassifier) classify(_ context.Context, task string) (jevAnswer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks = append(f.tasks, task)
	if f.err != nil {
		return jevAnswer{}, f.err
	}
	i := len(f.tasks) - 1
	if i >= len(f.answers) {
		i = len(f.answers) - 1
	}
	return f.answers[i], nil
}

func (f *fakeClassifier) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.tasks)
}

// upstreamRequest is what the fake OpenRouter saw in one request.
type upstreamRequest struct {
	body      map[string]any
	auth      string
	sessionID string
}

// fakeUpstream stands in for OpenRouter. It runs inside an httptest.Server
// (a real HTTP server on a random local port), in its own goroutine, so the
// recorded requests are guarded by a mutex.
type fakeUpstream struct {
	mu       sync.Mutex
	requests []upstreamRequest
	status   int
	reply    string
	ctype    string // Content-Type of the reply; "" means application/json
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.requests = append(f.requests, upstreamRequest{
		body:      body,
		auth:      r.Header.Get("Authorization"),
		sessionID: r.Header.Get("X-Session-Id"),
	})
	f.mu.Unlock()

	ctype := f.ctype
	if ctype == "" {
		ctype = "application/json"
	}
	w.Header().Set("Content-Type", ctype)
	w.WriteHeader(f.status)
	io.WriteString(w, f.reply)
}

func (f *fakeUpstream) models() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		m, _ := r.body["model"].(string)
		out = append(out, m)
	}
	return out
}

// newTestProxy wires a proxy to a fake JEV and a fake OpenRouter.
func newTestProxy(t *testing.T, mode routingMode, answers ...jevAnswer) (*proxy, *fakeClassifier, *fakeUpstream) {
	t.Helper()
	jev := &fakeClassifier{answers: answers}
	up := &fakeUpstream{status: http.StatusOK, reply: `{"ok":true}`}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close) // runs when the test ends, like defer for the whole test

	reqLog, err := openRequestLog(filepath.Join(t.TempDir(), "requests.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{
		mode:     mode,
		store:    newSessionStore(),
		classify: jev.classify,
		upstream: srv.URL,
		client:   srv.Client(),
		logger:   reqLog,
	}
	return p, jev, up
}

// ---------- request helpers ----------

var (
	ansFollow = ans(tierFollow, 0.99)
	ansThink  = ans(tierThink, 0.99)
)

// ans builds a JEV answer whose confidence and top probability are both p.
func ans(choice string, p float64) jevAnswer {
	return jevAnswer{Choice: choice, Confidence: p, Probabilities: map[string]float64{choice: p}}
}

// Conversations as Pi would send them. Each is the FULL history at that moment.
const (
	msgsFirst = `[{"role":"system","content":"You are Pi"},
		{"role":"user","content":"fix typo"}]`

	// agent called a tool; Pi sends the result back (no new user input)
	msgsToolTurn = `[{"role":"system","content":"You are Pi"},
		{"role":"user","content":"fix typo"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"c1","content":"package main"}]`

	// user typed a new task after the first one finished
	msgsFollowUp = `[{"role":"system","content":"You are Pi"},
		{"role":"user","content":"fix typo"},
		{"role":"assistant","content":"done"},
		{"role":"user","content":"rewrite everything"}]`
)

func bodyWith(messages string) string {
	return `{"model":"whatever-pi-picked","messages":` + messages + `}`
}

// send POSTs a body to the handler and returns the recorded response.
// httptest.NewRecorder is a fake ResponseWriter you can inspect afterwards.
func send(t *testing.T, p *proxy, session, body string) *httptest.ResponseRecorder {
	t.Helper() // failures point at the caller's line, not this one
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	if session != "" {
		req.Header.Set("X-Session-Id", session)
	}
	req.Header.Set("Authorization", "Bearer test-key")
	rec := httptest.NewRecorder()
	p.handle(rec, req)
	return rec
}

// ---------- routing: criteria 1–5 ----------

func TestRouting(t *testing.T) {
	type step struct {
		session   string
		messages  string
		wantModel string
	}
	cases := []struct {
		name      string
		modes     []routingMode
		answers   []jevAnswer
		steps     []step
		wantCalls int
	}{
		{
			name:    "first request classifies and routes to tier model",
			modes:   []routingMode{modeSticky, modeAdaptive},
			answers: []jevAnswer{ansFollow},
			steps: []step{
				{"s1", msgsFirst, modelByTier[tierFollow]},
			},
			wantCalls: 1,
		},
		{
			name:    "sticky ignores a new user task",
			modes:   []routingMode{modeSticky},
			answers: []jevAnswer{ansFollow, ansThink},
			steps: []step{
				{"s1", msgsFirst, modelByTier[tierFollow]},
				{"s1", msgsFollowUp, modelByTier[tierFollow]},
			},
			wantCalls: 1,
		},
		{
			name:    "adaptive reclassifies a new user task",
			modes:   []routingMode{modeAdaptive},
			answers: []jevAnswer{ansFollow, ansThink},
			steps: []step{
				{"s1", msgsFirst, modelByTier[tierFollow]},
				{"s1", msgsFollowUp, modelByTier[tierThink]},
			},
			wantCalls: 3, // first request 1, user message 2
		},
		{
			name:    "tool turn reuses the stored model",
			modes:   []routingMode{modeSticky, modeAdaptive},
			answers: []jevAnswer{ansFollow, ansThink},
			steps: []step{
				{"s1", msgsFirst, modelByTier[tierFollow]},
				{"s1", msgsToolTurn, modelByTier[tierFollow]},
			},
			wantCalls: 1,
		},
		{
			name:    "sessions do not overwrite each other",
			modes:   []routingMode{modeSticky, modeAdaptive},
			answers: []jevAnswer{ansFollow, ansThink},
			steps: []step{
				{"A", msgsFirst, modelByTier[tierFollow]},
				{"B", msgsFirst, modelByTier[tierThink]},
				{"A", msgsToolTurn, modelByTier[tierFollow]},
				{"B", msgsToolTurn, modelByTier[tierThink]},
			},
			wantCalls: 2,
		},
	}

	for _, tc := range cases {
		for _, mode := range tc.modes {
			// t.Run makes each case a named subtest: go test -run 'TestRouting/sticky'
			t.Run(fmt.Sprintf("%s/%s", mode, tc.name), func(t *testing.T) {
				p, jev, up := newTestProxy(t, mode, tc.answers...)

				for i, s := range tc.steps {
					rec := send(t, p, s.session, bodyWith(s.messages))
					if rec.Code != http.StatusOK {
						t.Fatalf("step %d: status %d, body %q", i, rec.Code, rec.Body)
					}
					if got := up.models()[i]; got != s.wantModel {
						t.Errorf("step %d (session %s): routed to %q, want %q", i, s.session, got, s.wantModel)
					}
					if got := up.requests[i].sessionID; got != s.session {
						t.Errorf("step %d: upstream X-Session-Id = %q, want %q", i, got, s.session)
					}
				}
				if got := jev.calls(); got != tc.wantCalls {
					t.Errorf("JEV calls = %d, want %d", got, tc.wantCalls)
				}
			})
		}
	}
}

// JEV gets the dossier: recent user messages (newest first), not the whole
// request. The system prompt is never part of it.
func TestClassifierGetsDossier(t *testing.T) {
	p, jev, _ := newTestProxy(t, modeAdaptive, ansFollow)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsFollowUp))

	want := []string{
		"User messages (newest first):\n- fix typo",
		"User messages (newest first):\n- rewrite everything\n- fix typo\n\nLast answer (start … end):\ndone",
	}
	messages, dossiers := split(jev.tasks)
	if !reflect.DeepEqual(dossiers, want) {
		t.Errorf("dossiers = %q, want %q", dossiers, want)
	}
	if !reflect.DeepEqual(messages, []string{"rewrite everything"}) {
		t.Errorf("message-only states = %q", messages)
	}
}

// After a proxy restart the session is unknown but the last message may be a
// tool result: classification must walk back to the user's task.
func TestUnknownSessionMidToolLoop(t *testing.T) {
	p, jev, up := newTestProxy(t, modeSticky, ansThink)
	rec := send(t, p, "s1", bodyWith(msgsToolTurn))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
	want := "User messages (newest first):\n- fix typo\n\nRecent tools:\nread"
	if !reflect.DeepEqual(jev.tasks, []string{want}) {
		t.Errorf("JEV states = %q, want %q", jev.tasks, want)
	}
	if got := up.models()[0]; got != modelByTier[tierThink] {
		t.Errorf("routed to %q, want %q", got, modelByTier[tierThink])
	}
}

// ---------- pure functions: criteria 6–7 ----------

func TestLastUserTask(t *testing.T) {
	cases := []struct {
		name     string
		messages string
		want     string
	}{
		{"single user message", msgsFirst, "fix typo"},
		{"walks back past tool turn", msgsToolTurn, "fix typo"},
		{"newest of several", msgsFollowUp, "rewrite everything"},
		{"content as parts array", `[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]`, "ab"},
		{"no user message", `[{"role":"system","content":"x"}]`, ""},
		{"empty", `[]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var msgs []chatMessage
			if err := json.Unmarshal([]byte(tc.messages), &msgs); err != nil {
				t.Fatal(err)
			}
			if got := lastUserTask(msgs); got != tc.want {
				t.Errorf("lastUserTask = %q, want %q", got, tc.want)
			}
		})
	}
}

// ---------- passthrough: criteria 8–10 ----------

func TestPassthrough(t *testing.T) {
	p, _, up := newTestProxy(t, modeSticky, ansFollow)
	up.status = http.StatusTeapot // any non-200, to prove status is relayed
	up.reply = `{"from":"upstream"}`

	in := `{"model":"pi-choice","session_id":"body-session","stream":true,"temperature":0.2,
		"tools":[{"type":"function","function":{"name":"read"}}],
		"messages":` + msgsToolTurn + `}`
	rec := send(t, p, "s1", in)

	// 8. body is unchanged except "model"
	var want map[string]any
	if err := json.Unmarshal([]byte(in), &want); err != nil {
		t.Fatal(err)
	}
	got := up.requests[0].body
	if got["model"] != modelByTier[tierFollow] {
		t.Errorf("model = %v, want %q", got["model"], modelByTier[tierFollow])
	}
	delete(want, "model")
	delete(got, "model")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body changed beyond model:\n got  %v\n want %v", got, want)
	}

	// 9. auth forwarded
	if a := up.requests[0].auth; a != "Bearer test-key" {
		t.Errorf("upstream Authorization = %q", a)
	}

	// 10. status, body and headers relayed
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusTeapot)
	}
	if b := rec.Body.String(); b != `{"from":"upstream"}` {
		t.Errorf("body = %q", b)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if m := rec.Header().Get("X-Routed-Model"); m != modelByTier[tierFollow] {
		t.Errorf("X-Routed-Model = %q", m)
	}
}

// ---------- failures: criteria 11–15 ----------

// Every bad request must be rejected before it costs a JEV call or reaches OpenRouter.
func TestRejectsBadRequests(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		session    string
		auth       string
		body       string
		wantStatus int
	}{
		{"GET", http.MethodGet, "s1", "Bearer k", bodyWith(msgsFirst), http.StatusMethodNotAllowed},
		{"missing session id", http.MethodPost, "", "Bearer k", bodyWith(msgsFirst), http.StatusBadRequest},
		{"missing auth", http.MethodPost, "s1", "", bodyWith(msgsFirst), http.StatusUnauthorized},
		{"invalid JSON", http.MethodPost, "s1", "Bearer k", `{nope`, http.StatusBadRequest},
		{"JSON not an object", http.MethodPost, "s1", "Bearer k", `[1,2]`, http.StatusBadRequest},
		{"no messages field", http.MethodPost, "s1", "Bearer k", `{"model":"x"}`, http.StatusBadRequest},
		{"empty messages", http.MethodPost, "s1", "Bearer k", bodyWith(`[]`), http.StatusBadRequest},
		{"no user message", http.MethodPost, "s1", "Bearer k", bodyWith(`[{"role":"system","content":"x"}]`), http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, jev, up := newTestProxy(t, modeAdaptive, ansFollow)

			req := httptest.NewRequest(tc.method, "/v1/chat/completions", strings.NewReader(tc.body))
			if tc.session != "" {
				req.Header.Set("X-Session-Id", tc.session)
			}
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			p.handle(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tc.wantStatus, rec.Body)
			}
			if n := jev.calls(); n != 0 {
				t.Errorf("JEV called %d times, want 0", n)
			}
			if n := len(up.models()); n != 0 {
				t.Errorf("upstream called %d times, want 0", n)
			}
		})
	}
}

// 14. A JEV failure no longer fails the request: it is forwarded to Terra, which
// is stored, and JEV is tried again at the next trigger.
func TestClassifierFailureRoutesToTerra(t *testing.T) {
	p, jev, up := newTestProxy(t, modeAdaptive, ansThink)
	jev.err = errors.New("jev down")

	if rec := send(t, p, "s1", bodyWith(msgsFirst)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if r, ok := p.store.get("s1"); !ok || r.tier != tierBuild {
		t.Fatalf("stored route = %+v (%v), want build", r, ok)
	}
	send(t, p, "s1", bodyWith(msgsToolTurn)) // no trigger: reuse, no retry
	jev.err = nil                            // JEV recovers
	send(t, p, "s1", bodyWith(msgsFollowUp))

	if jev.calls() != 3 {
		t.Errorf("JEV calls = %d, want 3", jev.calls())
	}
	want := []string{modelByTier[tierBuild], modelByTier[tierBuild], modelByTier[tierThink]}
	if got := up.models(); !reflect.DeepEqual(got, want) {
		t.Errorf("upstream models = %q, want %q", got, want)
	}
	l := logLines(t, p)[0]
	if l["rule"] != "unsure_default_terra" || l["jev_choice"] != nil || l["jev_probabilities"] != nil {
		t.Errorf("failure line: %v", l)
	}
	if l["jev_state"] == nil || l["jev_latency_ms"] == nil {
		t.Errorf("failure line should still show what was asked: %v", l)
	}
}

func TestUpstreamUnreachable(t *testing.T) {
	p, _, _ := newTestProxy(t, modeSticky, ansFollow)
	p.upstream = "http://127.0.0.1:1" // nothing listens on port 1
	p.client = http.DefaultClient

	if rec := send(t, p, "s1", bodyWith(msgsFirst)); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}

// ---------- concurrency: criterion 16 ----------

// Meaningful only with -race: the race detector flags unlocked map access.
func TestConcurrentSessions(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
	p.lease = 3 // so the lease counter is exercised too

	var wg sync.WaitGroup
	for _, session := range []string{"A", "B"} {
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msgs := msgsToolTurn
				if i%2 == 0 {
					msgs = msgsFollowUp
				}
				if rec := send(t, p, session, bodyWith(msgs)); rec.Code != http.StatusOK {
					t.Errorf("session %s req %d: status %d", session, i, rec.Code)
				}
			}()
		}
	}
	wg.Wait()
}

// ---------- request logging ----------

// logLines reads the proxy's request log; each line must be a JSON object.
// map[string]any (not logRecord) so the tests see which KEYS exist, even when null.
func logLines(t *testing.T, p *proxy) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(p.logger.path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

var logKeys = []string{"ts", "session_id", "turn", "last_role", "model", "status", "generation_id",
	"prompt_tokens", "cached_tokens", "cache_write_tokens", "completion_tokens", "cost", "latency_ms", "upstream_retries",
	"jev_state", "jev_state_full_length", "jev_choice", "jev_confidence", "jev_latency_ms", "jev_probabilities",
	"rule", "switched", "turns_since_switch", "effort_intent", "trigger",
	"jev_source", "jev_message_choice", "jev_message_probabilities", "jev_message_words",
	"task_goal", "user_message", "last_response"}

func wantKeys(t *testing.T, line map[string]any) {
	t.Helper()
	for _, k := range logKeys {
		if _, ok := line[k]; !ok {
			t.Errorf("log line misses key %q: %v", k, line)
		}
	}
	if len(line) != len(logKeys) {
		t.Errorf("log line has %d keys, want %d: %v", len(line), len(logKeys), line)
	}
}

const (
	// one line: a real SSE "data:" payload never contains a newline
	usageFull = `{"prompt_tokens":194,"completion_tokens":2,"cost":0.95,"prompt_tokens_details":{"cached_tokens":50,"cache_write_tokens":100}}`

	sseWithUsage = `: OPENROUTER PROCESSING

data: {"id":"gen-1","choices":[{"delta":{"content":"hi"}}]}

data: {"id":"gen-1","choices":[]}

data: {"id":"gen-1","choices":[],"usage":` + usageFull + `}

data: [DONE]

`
)

// Every forwarded request writes exactly one line with every field as a key
// (even when null): streaming, non-streaming and upstream error.
func TestRequestLogOneLinePerRequest(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		ctype      string
		reply      string
		wantID     any
		wantPrompt any
	}{
		{"streaming SSE", 200, "text/event-stream", sseWithUsage, "gen-1", float64(194)},
		{"non-streaming JSON", 200, "application/json", `{"id":"gen-2","usage":` + usageFull + `}`, "gen-2", float64(194)},
		{"upstream 500 without usage", 500, "application/json", `{"error":{"message":"boom"}}`, nil, nil},
		{"SSE without any usage", 200, "text/event-stream", "data: {\"id\":\"g\"}\n\ndata: [DONE]\n\n", "g", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _, up := newTestProxy(t, modeSticky, ansFollow)
			up.status, up.ctype, up.reply = tc.status, tc.ctype, tc.reply
			rec := send(t, p, "s1", bodyWith(msgsToolTurn))
			// the body must still reach Pi untouched
			if rec.Body.String() != tc.reply {
				t.Errorf("relayed body changed: %q", rec.Body)
			}

			lines := logLines(t, p)
			if len(lines) != 1 {
				t.Fatalf("got %d log lines, want 1", len(lines))
			}
			l := lines[0]
			wantKeys(t, l)
			if l["status"] != float64(tc.status) || l["session_id"] != "s1" || l["last_role"] != "tool" ||
				l["model"] != modelByTier[tierFollow] {
				t.Errorf("unexpected line: %v", l)
			}
			if l["generation_id"] != tc.wantID || l["prompt_tokens"] != tc.wantPrompt {
				t.Errorf("generation_id/prompt_tokens = %v/%v, want %v/%v",
					l["generation_id"], l["prompt_tokens"], tc.wantID, tc.wantPrompt)
			}
			if _, err := time.Parse(time.RFC3339Nano, l["ts"].(string)); err != nil {
				t.Errorf("ts is not RFC3339: %v", l["ts"])
			}
			if tc.wantPrompt != nil {
				if l["completion_tokens"] != float64(2) || l["cached_tokens"] != float64(50) ||
					l["cache_write_tokens"] != float64(100) || l["cost"] != 0.95 {
					t.Errorf("usage fields wrong: %v", l)
				}
			}
		})
	}
}

// A request that never reaches OpenRouter (rejected) is not logged;
// one where OpenRouter is unreachable is, with status null.
func TestRequestLogOnlyForwardedRequests(t *testing.T) {
	p, _, _ := newTestProxy(t, modeSticky, ansFollow)
	send(t, p, "", bodyWith(msgsFirst)) // rejected: no session id
	if n := len(logLines(t, p)); n != 0 {
		t.Fatalf("rejected request logged %d lines", n)
	}
	p.upstream = "http://127.0.0.1:1"
	p.client = http.DefaultClient
	send(t, p, "s1", bodyWith(msgsFirst))
	lines := logLines(t, p)
	if len(lines) != 1 || lines[0]["status"] != nil {
		t.Errorf("want 1 line with null status, got %v", lines)
	}
}

// turn counts 1, 2, 3 within a session and restarts for a new one.
func TestRequestLogTurnCounter(t *testing.T) {
	p, _, _ := newTestProxy(t, modeSticky, ansFollow)
	for _, s := range []string{"A", "A", "B", "A"} {
		send(t, p, s, bodyWith(msgsFirst))
	}
	want := []struct {
		session string
		turn    float64
	}{{"A", 1}, {"A", 2}, {"B", 1}, {"A", 3}}
	lines := logLines(t, p)
	if len(lines) != len(want) {
		t.Fatalf("got %d lines", len(lines))
	}
	for i, w := range want {
		if lines[i]["session_id"] != w.session || lines[i]["turn"] != w.turn {
			t.Errorf("line %d = %v/%v, want %v/%v", i, lines[i]["session_id"], lines[i]["turn"], w.session, w.turn)
		}
	}
}

// Absent fields are null, not 0; a reported 0 stays 0.
func TestRequestLogMissingIsNullNotZero(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  map[string]any
	}{
		{
			"no details, no cost",
			`{"id":"g","usage":{"prompt_tokens":10,"completion_tokens":3}}`,
			map[string]any{"prompt_tokens": float64(10), "completion_tokens": float64(3),
				"cached_tokens": nil, "cache_write_tokens": nil, "cost": nil},
		},
		{
			"explicit zeros",
			`{"id":"g","usage":{"prompt_tokens":10,"completion_tokens":3,"cost":0,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":0}}}`,
			map[string]any{"cached_tokens": float64(0), "cache_write_tokens": float64(0), "cost": float64(0)},
		},
		{
			"details without cache_write",
			`{"id":"g","usage":{"prompt_tokens_details":{"cached_tokens":0}}}`,
			map[string]any{"cached_tokens": float64(0), "cache_write_tokens": nil, "prompt_tokens": nil},
		},
	}
	for _, tc := range cases {
		for _, ctype := range []string{"application/json", "text/event-stream"} {
			t.Run(tc.name+"/"+ctype, func(t *testing.T) {
				p, _, up := newTestProxy(t, modeSticky, ansFollow)
				up.ctype, up.reply = ctype, tc.reply
				if ctype == "text/event-stream" {
					up.reply = "data: " + tc.reply + "\n\ndata: [DONE]\n\n"
				}
				send(t, p, "s1", bodyWith(msgsFirst))
				l := logLines(t, p)[0]
				for k, v := range tc.want {
					if l[k] != v { // l[k] is nil (interface) for JSON null
						t.Errorf("%s = %#v, want %#v", k, l[k], v)
					}
				}
			})
		}
	}
}

// Secrets must appear neither in the request log nor in the proxy's own log output.
func TestRequestLogNoSecrets(t *testing.T) {
	const apiKey, jevKey = "sk-or-TEST-SECRET-123", "jev-TEST-SECRET-456"

	var out bytes.Buffer // capture the standard logger (stderr by default)
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	p, jev, up := newTestProxy(t, modeAdaptive, ansFollow)
	p.classify = func(ctx context.Context, task string) (jevAnswer, error) {
		_ = jevKey // like main.go: the key lives in the closure only, never in a log call
		return jev.classify(ctx, task)
	}
	up.ctype, up.reply = "text/event-stream", sseWithUsage

	for _, m := range []string{msgsFirst, msgsFollowUp} { // one judge, then two
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(bodyWith(m)))
		req.Header.Set("X-Session-Id", "s1")
		req.Header.Set("Authorization", "Bearer "+apiKey)
		p.handle(httptest.NewRecorder(), req)
	}

	data, err := os.ReadFile(p.logger.path)
	if err != nil || len(data) == 0 {
		t.Fatalf("no request log: %v", err)
	}
	for _, secret := range []string{apiKey, jevKey, "Bearer"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("%q found in request log", secret)
		}
		if strings.Contains(out.String(), secret) {
			t.Errorf("%q found in proxy log output", secret)
		}
	}
}

// ---------- routing decisions in the log ----------

var jevKeys = []string{"jev_state", "jev_state_full_length", "jev_choice", "jev_confidence", "jev_latency_ms",
	"jev_probabilities", "jev_source", "jev_message_choice", "jev_message_probabilities", "jev_message_words"}

// wantJevNull asserts every jev_* key is PRESENT and null.
func wantJevNull(t *testing.T, l map[string]any) {
	t.Helper()
	for _, k := range jevKeys {
		if v, ok := l[k]; !ok || v != nil {
			t.Errorf("%s = %v (present=%v), want null", k, v, ok)
		}
	}
}

// userMsg builds a one-message conversation with the given user text.
func userMsg(t *testing.T, text string) string {
	t.Helper()
	b, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return `[{"role":"user","content":` + string(b) + `}]`
}

func TestLogRuleAdaptiveTierThenToolCall(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsToolTurn))
	lines := logLines(t, p)

	l := lines[0]
	if l["rule"] != "switch_down" || l["jev_state"] != "User messages (newest first):\n- fix typo" ||
		l["jev_state_full_length"] != float64(40) ||
		l["jev_choice"] != "follow" || l["jev_confidence"] != 0.99 {
		t.Errorf("tier line wrong: %v", l)
	}
	if ms, ok := l["jev_latency_ms"].(float64); !ok || ms < 0 {
		t.Errorf("jev_latency_ms = %v", l["jev_latency_ms"])
	}
	if lines[1]["rule"] != "reuse_on_tool_call" {
		t.Errorf("rule = %v", lines[1]["rule"])
	}
	wantJevNull(t, lines[1])
}

func TestLogRuleStickyReuse(t *testing.T) {
	p, _, _ := newTestProxy(t, modeSticky, ansFollow, ansThink)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsFollowUp)) // new user message, but sticky
	l := logLines(t, p)[1]
	if l["rule"] != "reuse_sticky" {
		t.Errorf("rule = %v", l["rule"])
	}
	wantJevNull(t, l)
}

func TestLogRuleFallbacks(t *testing.T) {
	cases := []struct {
		name   string
		answer jevAnswer
	}{
		{"below the bar", ans(tierThink, 0.50)},
		{"unknown label", ans("galaxy-brain", 0.99)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _, up := newTestProxy(t, modeSticky, tc.answer)
			send(t, p, "s1", bodyWith(msgsFirst))
			l := logLines(t, p)[0]
			if l["rule"] != "unsure_default_terra" || l["model"] != modelByTier[tierBuild] || up.models()[0] != modelByTier[tierBuild] {
				t.Errorf("rule=%v model=%v upstream=%v", l["rule"], l["model"], up.models())
			}
			if l["jev_choice"] != tc.answer.Choice {
				t.Errorf("jev_choice = %v", l["jev_choice"])
			}
		})
	}
}

// jev_state is exactly what JEV received, not shortened for the log.
func TestLogJevStateIsWholeDossier(t *testing.T) {
	p, jev, _ := newTestProxy(t, modeAdaptive, ansFollow)
	send(t, p, "s1", bodyWith(userMsg(t, strings.Repeat("ž😀", 300)))) // 600 characters
	l := logLines(t, p)[0]
	got, _ := l["jev_state"].(string)
	if got != jev.tasks[0] {
		t.Errorf("jev_state differs from what JEV received")
	}
	n := utf8.RuneCountInString(got)
	if n <= 500 || l["jev_state_full_length"] != float64(n) {
		t.Errorf("length = %d, jev_state_full_length = %v", n, l["jev_state_full_length"])
	}
}

func TestLogSwitchTracking(t *testing.T) {
	// adaptive + user turns: each request is classified, so answers pick the model
	p, jev, _ := newTestProxy(t, modeAdaptive, ansFollow)
	// set the answer before each request: both judges of that request give it
	for _, a := range []jevAnswer{ansFollow, ansFollow, ansThink, ansThink, ansFollow} {
		jev.answers = []jevAnswer{a}
		send(t, p, "A", bodyWith(msgsFollowUp))
	}
	wantSwitched := []bool{false, false, true, false, true}
	wantSince := []any{nil, float64(1), float64(0), float64(1), float64(0)}
	lines := logLines(t, p)
	for i, l := range lines {
		if l["switched"] != wantSwitched[i] || l["turns_since_switch"] != wantSince[i] {
			t.Errorf("request %d: switched=%v since=%v, want %v/%v", i, l["switched"], l["turns_since_switch"], wantSwitched[i], wantSince[i])
		}
	}
	// a new session starts over
	send(t, p, "B", bodyWith(msgsFirst))
	last := logLines(t, p)[5]
	if last["switched"] != false || last["turns_since_switch"] != nil {
		t.Errorf("new session: %v", last)
	}
}

// ---------- conversation context in the log ----------

// msg is one chat message; map[string]any lets content be a string, nil or parts.
type msg = map[string]any

// conv turns messages into the JSON array that bodyWith expects.
// "...msg" is a variadic parameter: pass any number of messages.
func conv(t *testing.T, msgs ...msg) string {
	t.Helper()
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func user(content any) msg      { return msg{"role": "user", "content": content} }
func assistant(content any) msg { return msg{"role": "assistant", "content": content} }
func toolResult() msg           { return msg{"role": "tool", "tool_call_id": "c1", "content": "tool output"} }

// toolCall is an assistant message that calls a tool (content is nil or "").
func toolCall(content any) msg {
	return msg{"role": "assistant", "content": content, "tool_calls": []any{
		msg{"id": "c1", "type": "function", "function": msg{"name": "read", "arguments": "{}"}},
	}}
}

func textParts(texts ...string) []any {
	var parts []any
	for _, s := range texts {
		parts = append(parts, msg{"type": "text", "text": s})
	}
	return parts
}

// wantField asserts the key is PRESENT and equals want (nil = JSON null).
// The presence check matters: a missing key also reads as nil from a map.
func wantField(t *testing.T, line map[string]any, key string, want any) {
	t.Helper()
	got, ok := line[key]
	if !ok {
		t.Errorf("%s: key missing", key)
		return
	}
	if got != want {
		t.Errorf("%s = %#v, want %#v", key, got, want)
	}
}

// logContext forwards one conversation and returns its log line.
func logContext(t *testing.T, messages string) map[string]any {
	t.Helper()
	p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
	if rec := send(t, p, "s1", bodyWith(messages)); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
	return logLines(t, p)[0]
}

// a, b, d: which messages the three fields are taken from.
func TestLogContextSelection(t *testing.T) {
	system := msg{"role": "system", "content": "You are Pi"}
	cases := []struct {
		name                   string
		messages               []msg
		goal, latest, response any // nil = JSON null
	}{
		{
			name:     "first message of a session",
			messages: []msg{system, user("fix typo")},
			goal:     "fix typo", latest: "fix typo", response: nil,
		},
		{
			name: "third user message",
			messages: []msg{system, user("one"), assistant("done one"),
				user("two"), assistant("done two"), user("three")},
			goal: "one", latest: "three", response: "done two",
		},
		{
			name: "tool turn: ignores assistant text after the latest user message",
			messages: []msg{user("one"), assistant("done one"), user("two"),
				assistant("let me look"), toolCall(nil), toolResult()},
			goal: "one", latest: "two", response: "done one",
		},
		{
			name: "content null with tool_calls is skipped",
			messages: []msg{user("one"), assistant("earlier text"), toolCall(nil),
				toolResult(), user("two")},
			goal: "one", latest: "two", response: "earlier text",
		},
		{
			name: "content empty string with tool_calls is skipped",
			messages: []msg{user("one"), assistant("earlier text"), toolCall(""),
				toolResult(), user("two")},
			goal: "one", latest: "two", response: "earlier text",
		},
		{
			name:     "only a null tool call before the user message",
			messages: []msg{user("one"), toolCall(nil), toolResult(), user("two")},
			goal:     "one", latest: "two", response: nil,
		},
		{
			name:     "only an empty tool call before the user message",
			messages: []msg{user("one"), toolCall(""), toolResult(), user("two")},
			goal:     "one", latest: "two", response: nil,
		},
		{
			name: "whitespace-only and empty parts count as empty",
			messages: []msg{user("one"), assistant("real text"), assistant(" \n\t "),
				assistant(textParts("", "  ")), user("two")},
			goal: "one", latest: "two", response: "real text",
		},
		{
			name: "text part arrays",
			messages: []msg{user(textParts("go", "al")), assistant(textParts("an", "swer")),
				user(textParts("ne", "xt"))},
			goal: "goal", latest: "next", response: "answer",
		},
		{
			name:     "whitespace-only user message is null",
			messages: []msg{user("  \n ")},
			goal:     nil, latest: nil, response: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := logContext(t, conv(t, tc.messages...))
			wantField(t, l, "task_goal", tc.goal)
			wantField(t, l, "user_message", tc.latest)
			wantField(t, l, "last_response", tc.response)
		})
	}
}

// c: head and tail of a long response survive, the middle is dropped.
func TestLogLastResponseHeadAndTail(t *testing.T) {
	// non-uniform patterns, so an off-by-one cut is visible
	head := strings.Repeat("abcdefghij", 20) // 200
	tail := strings.Repeat("0123456789", 20) // 200
	exactly400 := head + tail
	cases := []struct{ name, response, want string }{
		{"1000 chars", head + strings.Repeat("M", 600) + tail, head + " … " + tail},
		{"401 chars", head + "M" + tail, head + " … " + tail},
		{"exactly 400 is kept whole", exactly400, exactly400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := logContext(t, conv(t, user("one"), assistant(tc.response), user("two")))
			wantField(t, l, "last_response", tc.want)
		})
	}
}

// e: limits count characters, not bytes. Cyrillic letters are 2 bytes each.
func TestLogContextCyrillicTruncation(t *testing.T) {
	const ten = "абвгдежзий"           // 10 characters, 20 bytes
	goal := strings.Repeat(ten, 60)    // 600
	latest := strings.Repeat(ten, 120) // 1200
	head := strings.Repeat(ten, 20)    // 200
	tail := strings.Repeat("клмнопрсту", 20)
	response := head + strings.Repeat("я", 600) + tail

	l := logContext(t, conv(t, user(goal), assistant(response), user(latest)))

	want := map[string]struct {
		text  string
		runes int
	}{
		"task_goal":     {strings.Repeat(ten, 50), 500},
		"user_message":  {strings.Repeat(ten, 100), 1000},
		"last_response": {head + " … " + tail, 403},
	}
	for key, w := range want {
		wantField(t, l, key, w.text)
		// "got, _ :=" a failed type assertion gives "" instead of panicking
		got, _ := l[key].(string)
		// json.Marshal turns a half-cut character into U+FFFD, so check for that too
		if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("%s has a broken character", key)
		}
		if n := utf8.RuneCountInString(got); n != w.runes {
			t.Errorf("%s has %d characters, want %d", key, n, w.runes)
		}
	}
}

// f: logging must not change routing or what JEV is sent.
func TestContextLoggingDoesNotChangeRouting(t *testing.T) {
	type want struct{ model, rule string }
	cases := []struct {
		mode      routingMode
		want      []want
		wantAsked []string // the newest user message in each state JEV got
	}{
		{modeAdaptive, []want{
			{modelByTier[tierFollow], "switch_down"},
			{modelByTier[tierFollow], "reuse_on_tool_call"},
			{modelByTier[tierThink], "switch_up"},
		}, []string{"- fix typo", "- rewrite everything"}},
		{modeSticky, []want{
			{modelByTier[tierFollow], "switch_down"},
			{modelByTier[tierFollow], "reuse_on_tool_call"},
			{modelByTier[tierFollow], "reuse_sticky"},
		}, []string{"- fix typo"}},
	}
	for _, tc := range cases {
		t.Run(string(tc.mode), func(t *testing.T) {
			p, jev, up := newTestProxy(t, tc.mode, ansFollow, ansThink)
			for _, m := range []string{msgsFirst, msgsToolTurn, msgsFollowUp} {
				send(t, p, "s1", bodyWith(m))
			}
			lines, models := logLines(t, p), up.models()
			for i, w := range tc.want {
				if models[i] != w.model || lines[i]["rule"] != w.rule {
					t.Errorf("request %d: model=%q rule=%v, want %q/%q", i, models[i], lines[i]["rule"], w.model, w.rule)
				}
			}
			_, dossiers := split(jev.tasks)
			if len(dossiers) != len(tc.wantAsked) {
				t.Fatalf("dossiers = %q", dossiers)
			}
			for i, newest := range tc.wantAsked {
				if !strings.HasPrefix(dossiers[i], "User messages (newest first):\n"+newest) {
					t.Errorf("dossier %d = %q, want newest %q", i, dossiers[i], newest)
				}
			}
		})
	}
}

// g: the keys are there on every line (reuse turns too), null when absent.
func TestLogContextKeysAlwaysPresent(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsToolTurn))
	// a known session may send a history with no user message at all
	send(t, p, "s1", bodyWith(conv(t, toolCall(nil), toolResult())))

	lines := logLines(t, p)
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3", len(lines))
	}
	for _, l := range lines {
		wantKeys(t, l)
	}
	wantField(t, lines[1], "task_goal", "fix typo")
	wantField(t, lines[1], "user_message", "fix typo")
	wantField(t, lines[1], "last_response", nil)
	for _, key := range []string{"task_goal", "user_message", "last_response"} {
		wantField(t, lines[2], key, nil)
	}
}
