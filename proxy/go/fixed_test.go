package main

import (
	"net/http"
	"testing"
)

// Fixed mode: every request goes to the -tier model, JEV is never asked, and
// the log says rule "fixed" with trigger and all jev_* fields null.
func TestFixedMode(t *testing.T) {
	for name, tier := range tierByName {
		t.Run(name, func(t *testing.T) {
			p, jev, up := newTestProxy(t, modeFixed, ansThink, ansFollow)
			p.tier = tier
			const sessionID = "s1"
			// first request, a tool round, a tool error, a new user message
			for i, body := range []string{msgsFirst, msgsToolTurn, toolRound(t, bashFailure), msgsFollowUp} {
				if rec := send(t, p, sessionID, bodyWith(body)); rec.Code != http.StatusOK {
					t.Fatalf("request %d: status %d, body %q", i, rec.Code, rec.Body)
				}
			}
			for i, got := range up.models() {
				if got != modelByTier[tier] {
					t.Errorf("request %d routed to %q, want %q", i, got, modelByTier[tier])
				}
				if got := up.requests[i].sessionID; got != sessionID {
					t.Errorf("request %d: upstream X-Session-Id = %q, want %q", i, got, sessionID)
				}
			}
			if n := jev.calls(); n != 0 {
				t.Errorf("JEV called %d times, want 0", n)
			}
			for i, l := range logLines(t, p) {
				if l["rule"] != ruleFixed {
					t.Errorf("line %d: rule = %v, want %q", i, l["rule"], ruleFixed)
				}
				for _, k := range []string{"trigger", "jev_state", "jev_choice", "jev_confidence",
					"jev_latency_ms", "jev_probabilities", "jev_source", "jev_message_choice"} {
					if l[k] != nil {
						t.Errorf("line %d: %s = %v, want null", i, k, l[k])
					}
				}
			}
		})
	}
}

func TestFixedTierFlag(t *testing.T) {
	cases := []struct {
		mode    routingMode
		name    string
		want    string
		wantErr bool
	}{
		{modeFixed, "luna", tierFollow, false},
		{modeFixed, "terra", tierBuild, false},
		{modeFixed, "sol", tierThink, false},
		{modeFixed, "", "", true},       // fixed needs a tier
		{modeFixed, "gpt", "", true},    // unknown tier
		{modeAdaptive, "sol", "", true}, // a tier outside fixed mode is a mistake
		{modeAdaptive, "", "", false},
		{modeSticky, "", "", false},
		{"random", "", "", true},
	}
	for _, c := range cases {
		got, err := fixedTier(c.mode, c.name)
		if got != c.want || (err != nil) != c.wantErr {
			t.Errorf("fixedTier(%q, %q) = %q, %v; want %q, error %v", c.mode, c.name, got, err, c.want, c.wantErr)
		}
	}
}

// With an upstream key configured the proxy sends it to OpenRouter and ignores
// whatever key Pi sent (so Pi in the benchmark sandbox can run with a dummy key).
func TestUpstreamKeyReplacesPiKey(t *testing.T) {
	p, _, up := newTestProxy(t, modeFixed, ansThink, ansFollow)
	p.tier = tierFollow
	p.upstreamKey = "proxy-held-key"
	if rec := send(t, p, "s1", bodyWith(msgsFirst)); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
	if a := up.requests[0].auth; a != "Bearer proxy-held-key" {
		t.Errorf("upstream Authorization = %q, want the proxy's own key", a)
	}
}
