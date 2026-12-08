package main

// The bars JEV's TOP PROBABILITY (not "confidence") must reach to move a session.
// PLACEHOLDERS: to be tuned in the replay bench. Going down is harder, because a
// wrong step down costs quality while a wrong step up only costs money.
const (
	upBar   = 0.6
	downBar = 0.8
)

// Why a model was picked; written to the request log's "rule" field.
const (
	ruleSwitchUp           = "switch_up"
	ruleSwitchDown         = "switch_down"
	ruleStay               = "stay"
	ruleNoDownAfterError   = "no_down_after_error"
	ruleNoUpAfterError     = "no_up_after_error"
	ruleUnsureStay         = "unsure_stay"
	ruleUnsureDefaultTerra = "unsure_default_terra"

	// JEV was not asked
	ruleReuseOnToolCall = "reuse_on_tool_call"
	ruleReuseSticky     = "reuse_sticky"
)

var tierRank = map[string]int{tierFollow: 0, tierBuild: 1, tierThink: 2}

// decide is the rule table. current is the session's tier, "" if it has none yet;
// a session without one is judged as if it were on Terra (build). A tool error
// never moves a session: it blocks a step up and a step down.
func decide(answer jevAnswer, jevErr error, current string, afterToolError bool) (tier, rule string) {
	base := current
	if base == "" {
		base = tierBuild
	}
	// "v, ok := m[key]": ok is false when the map has no such key (unknown label)
	rank, known := tierRank[answer.Choice]
	if jevErr == nil && known {
		top := answer.topProbability()
		// a switch with no condition picks the first case that is true
		switch {
		case rank == tierRank[base]:
			return base, ruleStay
		case rank > tierRank[base] && afterToolError:
			if current != "" {
				return current, ruleNoUpAfterError
			}
			// no model yet: fall out of the switch to the unsure row
		case rank > tierRank[base] && top >= upBar:
			return answer.Choice, ruleSwitchUp
		case rank < tierRank[base] && afterToolError:
			return base, ruleNoDownAfterError
		case rank < tierRank[base] && top >= downBar:
			return answer.Choice, ruleSwitchDown
		}
	}
	// unsure: below the bar, unknown label, or JEV failed. Don't switch.
	if current == "" {
		return tierBuild, ruleUnsureDefaultTerra
	}
	return current, ruleUnsureStay
}
