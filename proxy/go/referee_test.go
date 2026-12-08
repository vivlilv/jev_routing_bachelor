package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// isDossier tells the two judges' calls apart: only the dossier has this header.
func isDossier(state string) bool { return strings.HasPrefix(state, "User messages (newest first):") }

// split sorts recorded states by judge. The two calls of one request run at the
// same time, so their ORDER is random and no test may depend on it.
func split(states []string) (messages, dossiers []string) {
	for _, s := range states {
		if isDossier(s) {
			dossiers = append(dossiers, s)
		} else {
			messages = append(messages, s)
		}
	}
	return
}

// judges is a fake JEV with one fixed answer per judge.
type judges struct {
	a, b       jevAnswer // a = message alone, b = dossier
	aErr, bErr error
	// barrier, when set, holds every call until two have arrived
	barrier chan struct{}

	mu       sync.Mutex // the two judges call at once
	states   []string
	timedOut bool // a call waited at the barrier and no second one came
}

func (j *judges) classify(_ context.Context, state string) (jevAnswer, error) {
	j.mu.Lock()
	j.states = append(j.states, state)
	if j.barrier != nil && len(j.states) == 2 {
		close(j.barrier) // closing a channel releases everyone waiting on it
	}
	j.mu.Unlock()
	if j.barrier != nil { // wait outside the lock, or the second call can't arrive
		// select waits for whichever channel is ready first
		select {
		case <-j.barrier:
		case <-time.After(2 * time.Second):
			j.mu.Lock()
			j.timedOut = true
			j.mu.Unlock()
		}
	}
	if isDossier(state) {
		return j.b, j.bErr
	}
	return j.a, j.aErr
}

// proxyOn is a proxy whose session "s1" already runs on the given tier, so the
// next user message has the user_message trigger.
func proxyOn(t *testing.T, tier string, j *judges) (*proxy, *fakeUpstream) {
	t.Helper()
	p, _, up := newTestProxy(t, modeAdaptive, ansFollow)
	p.classify = j.classify
	p.store.set("s1", route{tier: tier})
	return p, up
}

// ask sends one new user message and returns its log line.
func ask(t *testing.T, p *proxy, text string) map[string]any {
	t.Helper()
	if rec := send(t, p, "s1", bodyWith(userMsg(t, text))); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
	lines := logLines(t, p)
	return lines[len(lines)-1]
}

const (
	turn11     = "Design how the proxy should behave when JEV is down. Compare 3 options and recommend one. Don't write code."
	shortReply = "yes, do it"
	renameTask = "Rename the variable total to cartTotal everywhere and rerun the tests please" // 12 words
	sevenWords = "one two three four five six seven"
	eightWords = sevenWords + " eight"
)

func TestTwoJudges(t *testing.T) {
	down := errors.New("jev down")
	cases := []struct {
		name       string
		current    string
		message    string
		judges     *judges
		wantTier   string
		wantRule   string
		wantSource string
	}{
		{"smoke test turn 11", tierFollow, turn11,
			&judges{a: ans(tierThink, 1.0), b: ans(tierFollow, 0.60)}, tierThink, "switch_up", "message"},
		{"short reply: A ignored", tierFollow, shortReply,
			&judges{a: ans(tierThink, 1.0), b: ans(tierBuild, 0.85)}, tierBuild, "switch_up", "dossier"},
		{"12 words, A says stay", tierFollow, renameTask,
			&judges{a: ans(tierFollow, 0.95), b: ans(tierFollow, 0.70)}, tierFollow, "stay", "message"},
		{"A unsure, B sure", tierFollow, turn11,
			&judges{a: ans(tierThink, 0.5), b: ans(tierBuild, 0.9)}, tierBuild, "switch_up", "dossier"},
		{"both unsure on Sol", tierThink, turn11,
			&judges{a: ans(tierFollow, 0.7), b: ans(tierBuild, 0.5)}, tierThink, "unsure_stay", "dossier"},
		{"A fails, B used", tierFollow, turn11,
			&judges{aErr: down, b: ans(tierBuild, 0.9)}, tierBuild, "switch_up", "dossier"},
		{"B fails, A used", tierFollow, turn11,
			&judges{a: ans(tierThink, 1.0), bErr: down}, tierThink, "switch_up", "message"},
		{"both fail", tierThink, turn11,
			&judges{aErr: down, bErr: down}, tierThink, "unsure_stay", "dossier"},

		{"7 words: too short for A", tierFollow, sevenWords,
			&judges{a: ans(tierThink, 1.0), b: ans(tierBuild, 0.9)}, tierBuild, "switch_up", "dossier"},
		{"8 words: A counts", tierFollow, eightWords,
			&judges{a: ans(tierThink, 1.0), b: ans(tierBuild, 0.9)}, tierThink, "switch_up", "message"},
		// A may only hold the current tier if it is at least as sure as the up bar
		{"weak A stay loses to sure B", tierFollow, turn11,
			&judges{a: ans(tierFollow, 0.34), b: ans(tierThink, 0.99)}, tierThink, "switch_up", "dossier"},
		{"A stay at the up bar wins", tierFollow, turn11,
			&judges{a: ans(tierFollow, upBar), b: ans(tierThink, 0.99)}, tierFollow, "stay", "message"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, up := proxyOn(t, tc.current, tc.judges)
			l := ask(t, p, tc.message)
			if got := up.models()[0]; got != modelByTier[tc.wantTier] {
				t.Errorf("model = %q, want %q", got, modelByTier[tc.wantTier])
			}
			wantField(t, l, "rule", tc.wantRule)
			wantField(t, l, "jev_source", tc.wantSource)
		})
	}
}

// What each judge is sent, and which log field holds which answer.
func TestTwoJudgesLog(t *testing.T) {
	j := &judges{a: ans(tierThink, 1.0), b: ans(tierFollow, 0.60)}
	p, _ := proxyOn(t, tierFollow, j)
	l := ask(t, p, turn11)

	messages, dossiers := split(j.states)
	if len(messages) != 1 || messages[0] != turn11 || len(dossiers) != 1 {
		t.Fatalf("JEV states = %q", j.states)
	}
	// the old jev_* fields stay judge B, so old logs remain comparable
	wantField(t, l, "jev_state", dossiers[0])
	wantField(t, l, "jev_choice", "follow")
	wantField(t, l, "jev_confidence", 0.60)
	wantField(t, l, "jev_message_choice", "think")
	wantField(t, l, "jev_message_words", float64(len(strings.Fields(turn11))))
	for key, want := range map[string]string{"jev_probabilities": "follow", "jev_message_probabilities": "think"} {
		// a JSON object decodes into map[string]any
		if probs, _ := l[key].(map[string]any); probs[want] == nil {
			t.Errorf("%s = %v, want a %q entry", key, l[key], want)
		}
	}
}

// A failed judge leaves its own fields null; the word count is still known.
func TestTwoJudgesFailureIsNull(t *testing.T) {
	down := errors.New("jev down")
	p, _ := proxyOn(t, tierFollow, &judges{aErr: down, bErr: down})
	l := ask(t, p, shortReply)
	for _, key := range []string{"jev_choice", "jev_probabilities", "jev_message_choice", "jev_message_probabilities"} {
		wantField(t, l, key, nil)
	}
	wantField(t, l, "jev_message_words", float64(3))
	wantField(t, l, "status", float64(http.StatusOK))
}

// Judge A's state is cut to 4,000 characters (not bytes).
func TestMessageJudgeIsCapped(t *testing.T) {
	j := &judges{a: ans(tierThink, 1.0), b: ans(tierBuild, 0.9)}
	p, _ := proxyOn(t, tierFollow, j)
	ask(t, p, strings.Repeat("ž", 5000))
	messages, _ := split(j.states)
	if len(messages) != 1 || utf8.RuneCountInString(messages[0]) != 4000 {
		t.Fatalf("message judge got %d states", len(messages))
	}
}

// No timing: each call is held until both have arrived. One-after-the-other
// calls can never meet, so the first one times out and the test fails.
func TestJudgesRunInParallel(t *testing.T) {
	j := &judges{a: ansThink, b: ansThink, barrier: make(chan struct{})}
	p, _ := proxyOn(t, tierFollow, j)
	l := ask(t, p, turn11)
	if len(j.states) != 2 || j.timedOut {
		t.Fatalf("JEV calls = %d, timed out = %v: want 2 calls in flight at once", len(j.states), j.timedOut)
	}
	if _, ok := l["jev_latency_ms"].(float64); !ok {
		t.Errorf("jev_latency_ms = %v", l["jev_latency_ms"])
	}
}

// Only a user message has two judges.
func TestOtherTriggersAskOnce(t *testing.T) {
	cases := []struct {
		trigger string
		known   bool
		output  string // the tool result sent
	}{
		{"first_request", false, "ok"},
		{"lease", true, "ok"},
		{"tool_error", true, bashFailure},
	}
	for _, tc := range cases {
		t.Run(tc.trigger, func(t *testing.T) {
			j := &judges{a: ansThink, b: ansFollow}
			p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
			p.classify, p.lease = j.classify, 1
			if tc.known {
				p.store.set("s1", route{tier: tierFollow})
			}
			send(t, p, "s1", bodyWith(toolRound(t, tc.output)))

			l := logLines(t, p)[0]
			wantField(t, l, "trigger", tc.trigger)
			wantField(t, l, "jev_source", "dossier")
			for _, key := range []string{"jev_message_choice", "jev_message_probabilities", "jev_message_words"} {
				wantField(t, l, key, nil)
			}
			if len(j.states) != 1 || !isDossier(j.states[0]) {
				t.Errorf("JEV states = %q, want one dossier", j.states)
			}
		})
	}
}
