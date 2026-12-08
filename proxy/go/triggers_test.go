package main

import (
	"reflect"
	"testing"
)

// toolRound is a conversation ending in one bash result.
func toolRound(t *testing.T, output string) string {
	t.Helper()
	return conv(t, user("run the tests"),
		msg{"role": "assistant", "content": nil, "tool_calls": []any{
			msg{"id": "c1", "type": "function", "function": msg{"name": "bash", "arguments": "{}"}},
		}},
		msg{"role": "tool", "tool_call_id": "c1", "content": output})
}

const bashFailure = "--- FAIL: TestCart\nFAIL\n\n\nCommand exited with code 1"

// triggersOf reads the "trigger" field of every log line (nil = JEV not asked).
func triggersOf(t *testing.T, p *proxy) []any {
	t.Helper()
	var out []any
	for _, l := range logLines(t, p) {
		out = append(out, l["trigger"])
	}
	return out
}

func TestTriggers(t *testing.T) {
	ok := toolRound(t, "ok")
	failed := toolRound(t, bashFailure)
	task := conv(t, user("next task"))

	cases := []struct {
		name  string
		mode  routingMode
		lease int
		sends []string
		want  []any
	}{
		{"first, user, tool error", modeAdaptive, 0,
			[]string{task, ok, failed, task},
			[]any{"first_request", nil, "tool_error", "user_message"}},
		{"a session first seen mid tool loop", modeAdaptive, 8,
			[]string{failed}, []any{"first_request"}},
		{"lease: every 3rd round", modeAdaptive, 3,
			[]string{task, ok, ok, ok, ok, ok, ok},
			[]any{"first_request", nil, nil, "lease", nil, nil, "lease"}},
		{"a tool error restarts the lease", modeAdaptive, 3,
			[]string{task, ok, failed, ok, ok, ok},
			[]any{"first_request", nil, "tool_error", nil, nil, "lease"}},
		{"a user message restarts the lease", modeAdaptive, 3,
			[]string{task, ok, ok, task, ok, ok, ok},
			[]any{"first_request", nil, nil, "user_message", nil, nil, "lease"}},
		{"lease 0 is off", modeAdaptive, 0,
			[]string{task, ok, ok, ok, ok, ok, ok, ok, ok, ok, ok},
			[]any{"first_request", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil}},
		{"sticky asks once", modeSticky, 1,
			[]string{task, failed, ok, task},
			[]any{"first_request", nil, nil, nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, jev, _ := newTestProxy(t, tc.mode, ans(tierBuild, 0.9))
			p.lease = tc.lease
			asked := 0
			for _, m := range tc.sends {
				send(t, p, "s1", bodyWith(m))
			}
			for _, w := range tc.want {
				switch w {
				case nil:
				case "user_message":
					asked += 2 // two judges
				default:
					asked++
				}
			}
			if got := triggersOf(t, p); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("triggers = %v, want %v", got, tc.want)
			}
			if jev.calls() != asked {
				t.Errorf("JEV calls = %d, want %d", jev.calls(), asked)
			}
		})
	}
}

// After a tool error JEV sees the error, but the session moves neither up nor down.
func TestToolErrorRouting(t *testing.T) {
	p, jev, up := newTestProxy(t, modeAdaptive, ansThink, ansFollow, ansFollow)
	send(t, p, "s1", bodyWith(conv(t, user("plan it"))))
	send(t, p, "s1", bodyWith(toolRound(t, bashFailure)))

	if l := logLines(t, p)[1]; l["rule"] != "no_down_after_error" {
		t.Errorf("rule = %v", l["rule"])
	}
	if got := up.models()[1]; got != modelByTier[tierThink] {
		t.Errorf("model = %q, want Sol kept", got)
	}
	want := "User messages (newest first):\n- run the tests\n\nRecent tools:\nbash\n\nTool error:\nbash\n" + bashFailure
	if jev.tasks[1] != want {
		t.Errorf("dossier = %q, want %q", jev.tasks[1], want)
	}
}
