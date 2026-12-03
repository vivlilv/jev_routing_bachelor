package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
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
	body map[string]any
	auth string
}

// fakeUpstream stands in for OpenRouter. It runs inside an httptest.Server
// (a real HTTP server on a random local port), in its own goroutine, so the
// recorded requests are guarded by a mutex.
type fakeUpstream struct {
	mu       sync.Mutex
	requests []upstreamRequest
	status   int
	reply    string
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.requests = append(f.requests, upstreamRequest{body: body, auth: r.Header.Get("Authorization")})
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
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

	p := &proxy{
		mode:     mode,
		store:    newSessionStore(),
		classify: jev.classify,
		upstream: srv.URL,
		client:   srv.Client(),
	}
	return p, jev, up
}

// ---------- request helpers ----------

var (
	ansEasy    = jevAnswer{Choice: "easy", Confidence: 0.99}
	ansComplex = jevAnswer{Choice: "complex", Confidence: 0.99}
)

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
			answers: []jevAnswer{ansEasy},
			steps: []step{
				{"s1", msgsFirst, modelByTier["easy"]},
			},
			wantCalls: 1,
		},
		{
			name:    "sticky ignores a new user task",
			modes:   []routingMode{modeSticky},
			answers: []jevAnswer{ansEasy, ansComplex},
			steps: []step{
				{"s1", msgsFirst, modelByTier["easy"]},
				{"s1", msgsFollowUp, modelByTier["easy"]},
			},
			wantCalls: 1,
		},
		{
			name:    "adaptive reclassifies a new user task",
			modes:   []routingMode{modeAdaptive},
			answers: []jevAnswer{ansEasy, ansComplex},
			steps: []step{
				{"s1", msgsFirst, modelByTier["easy"]},
				{"s1", msgsFollowUp, modelByTier["complex"]},
			},
			wantCalls: 2,
		},
		{
			name:    "tool turn reuses the stored model",
			modes:   []routingMode{modeSticky, modeAdaptive},
			answers: []jevAnswer{ansEasy, ansComplex},
			steps: []step{
				{"s1", msgsFirst, modelByTier["easy"]},
				{"s1", msgsToolTurn, modelByTier["easy"]},
			},
			wantCalls: 1,
		},
		{
			name:    "sessions do not overwrite each other",
			modes:   []routingMode{modeSticky, modeAdaptive},
			answers: []jevAnswer{ansEasy, ansComplex},
			steps: []step{
				{"A", msgsFirst, modelByTier["easy"]},
				{"B", msgsFirst, modelByTier["complex"]},
				{"A", msgsToolTurn, modelByTier["easy"]},
				{"B", msgsToolTurn, modelByTier["complex"]},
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
				}
				if got := jev.calls(); got != tc.wantCalls {
					t.Errorf("JEV calls = %d, want %d", got, tc.wantCalls)
				}
			})
		}
	}
}

// JEV must see only the newest user message, not the whole conversation.
func TestClassifierGetsNewestUserMessage(t *testing.T) {
	p, jev, _ := newTestProxy(t, modeAdaptive, ansEasy)
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsFollowUp))

	want := []string{"fix typo", "rewrite everything"}
	if !reflect.DeepEqual(jev.tasks, want) {
		t.Errorf("JEV tasks = %q, want %q", jev.tasks, want)
	}
}

// After a proxy restart the session is unknown but the last message may be a
// tool result: classification must walk back to the user's task.
func TestUnknownSessionMidToolLoop(t *testing.T) {
	p, jev, up := newTestProxy(t, modeSticky, ansComplex)
	rec := send(t, p, "s1", bodyWith(msgsToolTurn))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(jev.tasks, []string{"fix typo"}) {
		t.Errorf("JEV tasks = %q, want [\"fix typo\"]", jev.tasks)
	}
	if got := up.models()[0]; got != modelByTier["complex"] {
		t.Errorf("routed to %q, want %q", got, modelByTier["complex"])
	}
}

// ---------- pure functions: criteria 6–7 ----------

func TestSelectModel(t *testing.T) {
	cases := []struct {
		name   string
		answer jevAnswer
		want   string
	}{
		{"confident easy", jevAnswer{"easy", 0.99}, modelByTier["easy"]},
		{"confident complex", jevAnswer{"complex", 0.90}, modelByTier["complex"]},
		{"exactly at threshold", jevAnswer{"mid", confidenceThreshold}, modelByTier["mid"]},
		{"low confidence", jevAnswer{"complex", 0.50}, defaultModel},
		{"unknown tier", jevAnswer{"galaxy-brain", 0.99}, defaultModel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectModel(tc.answer); got != tc.want {
				t.Errorf("selectModel(%+v) = %q, want %q", tc.answer, got, tc.want)
			}
		})
	}
}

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
	p, _, up := newTestProxy(t, modeSticky, ansEasy)
	up.status = http.StatusTeapot // any non-200, to prove status is relayed
	up.reply = `{"from":"upstream"}`

	in := `{"model":"pi-choice","stream":true,"temperature":0.2,
		"tools":[{"type":"function","function":{"name":"read"}}],
		"messages":` + msgsToolTurn + `}`
	rec := send(t, p, "s1", in)

	// 8. body is unchanged except "model"
	var want map[string]any
	if err := json.Unmarshal([]byte(in), &want); err != nil {
		t.Fatal(err)
	}
	got := up.requests[0].body
	if got["model"] != modelByTier["easy"] {
		t.Errorf("model = %v, want %q", got["model"], modelByTier["easy"])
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
	if m := rec.Header().Get("X-Routed-Model"); m != modelByTier["easy"] {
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
			p, jev, up := newTestProxy(t, modeAdaptive, ansEasy)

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

// 14. A JEV failure returns 502 and stores nothing, so the next request retries.
func TestClassifierFailureIsNotStored(t *testing.T) {
	p, jev, up := newTestProxy(t, modeSticky, ansEasy)
	jev.err = errors.New("jev down")

	if rec := send(t, p, "s1", bodyWith(msgsFirst)); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if _, ok := p.store.get("s1"); ok {
		t.Fatal("failed classification was stored")
	}

	jev.err = nil // JEV recovers
	if rec := send(t, p, "s1", bodyWith(msgsToolTurn)); rec.Code != http.StatusOK {
		t.Fatalf("retry status = %d, want 200", rec.Code)
	}
	if jev.calls() != 2 {
		t.Errorf("JEV calls = %d, want 2 (failure + retry)", jev.calls())
	}
	if got := up.models(); len(got) != 1 || got[0] != modelByTier["easy"] {
		t.Errorf("upstream models = %q", got)
	}
}

func TestUpstreamUnreachable(t *testing.T) {
	p, _, _ := newTestProxy(t, modeSticky, ansEasy)
	p.upstream = "http://127.0.0.1:1" // nothing listens on port 1
	p.client = http.DefaultClient

	if rec := send(t, p, "s1", bodyWith(msgsFirst)); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}

// ---------- concurrency: criterion 16 ----------

// Meaningful only with -race: the race detector flags unlocked map access.
func TestConcurrentSessions(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansEasy)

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
