package main

import (
	"errors"
	"testing"
)

// Every row of the rule table. "" as current means the session has no tier yet.
func TestDecide(t *testing.T) {
	failed := errors.New("jev down")
	cases := []struct {
		name       string
		current    string
		answer     jevAnswer
		err        error
		afterError bool
		wantTier   string
		wantRule   string
	}{
		{"up at the bar", tierBuild, ans(tierThink, upBar), nil, false, tierThink, ruleSwitchUp},
		{"up from luna", tierFollow, ans(tierBuild, 0.7), nil, false, tierBuild, ruleSwitchUp},
		{"no up after an error", tierBuild, ans(tierThink, 0.9), nil, true, tierBuild, ruleNoUpAfterError},
		{"no up from luna after an error", tierFollow, ans(tierThink, 0.9), nil, true, tierFollow, ruleNoUpAfterError},
		{"unsure higher after an error", tierFollow, ans(tierThink, 0.4), nil, true, tierFollow, ruleNoUpAfterError},
		{"higher after an error, no tier", "", ans(tierThink, 0.9), nil, true, tierBuild, ruleUnsureDefaultTerra},
		{"down at the bar", tierThink, ans(tierFollow, downBar), nil, false, tierFollow, ruleSwitchDown},
		{"no down after an error", tierThink, ans(tierFollow, 0.99), nil, true, tierThink, ruleNoDownAfterError},
		{"unsure lower after an error", tierThink, ans(tierBuild, 0.4), nil, true, tierThink, ruleNoDownAfterError},
		{"same tier, sure", tierThink, ans(tierThink, 0.99), nil, false, tierThink, ruleStay},
		{"same tier, unsure", tierFollow, ans(tierFollow, 0.34), nil, false, tierFollow, ruleStay},

		{"below up bar on terra", tierBuild, ans(tierThink, 0.59), nil, false, tierBuild, ruleUnsureStay},
		{"below down bar on sol", tierThink, ans(tierBuild, 0.79), nil, false, tierThink, ruleUnsureStay},
		{"unknown label on terra", tierBuild, ans("galaxy", 0.99), nil, false, tierBuild, ruleUnsureStay},
		{"jev failed on sol", tierThink, jevAnswer{}, failed, false, tierThink, ruleUnsureStay},
		{"below up bar on luna", tierFollow, ans(tierThink, 0.5), nil, false, tierFollow, ruleUnsureStay},
		{"jev failed on luna", tierFollow, jevAnswer{}, failed, true, tierFollow, ruleUnsureStay},
		{"unknown label on luna", tierFollow, ans("galaxy", 0.99), nil, false, tierFollow, ruleUnsureStay},
		{"jev failed, no tier", "", jevAnswer{}, failed, false, tierBuild, ruleUnsureDefaultTerra},
		{"unsure think, no tier", "", ans(tierThink, 0.5), nil, false, tierBuild, ruleUnsureDefaultTerra},
		{"unsure follow, no tier", "", ans(tierFollow, 0.7), nil, false, tierBuild, ruleUnsureDefaultTerra},

		// a first request is judged as if it were on Terra
		{"first: sure think", "", ans(tierThink, 0.6), nil, false, tierThink, ruleSwitchUp},
		{"first: sure follow", "", ans(tierFollow, 0.8), nil, false, tierFollow, ruleSwitchDown},
		{"first: build", "", ans(tierBuild, 0.4), nil, false, tierBuild, ruleStay},

		// the bars use the top probability, not "confidence"
		{"confidence is ignored", tierBuild, jevAnswer{Choice: tierThink, Confidence: 0.1,
			Probabilities: map[string]float64{tierThink: 0.65}}, nil, false, tierThink, ruleSwitchUp},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tier, rule := decide(tc.answer, tc.err, tc.current, tc.afterError)
			if tier != tc.wantTier || rule != tc.wantRule {
				t.Errorf("got %s/%s, want %s/%s", tier, rule, tc.wantTier, tc.wantRule)
			}
		})
	}
}

// No rule sets an effort now: the key stays in the log as null, and the request
// body gets no "reasoning".
func TestEffortIntentIsNull(t *testing.T) {
	p, _, up := newTestProxy(t, modeAdaptive, ansFollow, ans(tierThink, 0.5))
	send(t, p, "s1", bodyWith(msgsFirst))
	send(t, p, "s1", bodyWith(msgsFollowUp)) // unsure on Luna
	for i, l := range logLines(t, p) {
		wantField(t, l, "effort_intent", nil)
		if _, sent := up.requests[i].body["reasoning"]; sent {
			t.Errorf("request %d: reasoning was written into the body", i)
		}
	}
	if got := up.models()[1]; got != modelByTier[tierFollow] {
		t.Errorf("unsure on Luna routed to %q, want Luna", got)
	}
}
