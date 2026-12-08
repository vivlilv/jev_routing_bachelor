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
	ruleUnsureStay         = "unsure_stay"
	ruleUnsureLunaToTerra  = "unsure_luna_to_terra"
	ruleUnsureDefaultTerra = "unsure_default_terra"

	// JEV was not asked
	ruleReuseOnToolCall = "reuse_on_tool_call"
	ruleReuseSticky     = "reuse_sticky"
)

const effortMedium = "medium"

var tierRank = map[string]int{tierFollow: 0, tierBuild: 1, tierThink: 2}

// decide is the rule table. current is the session's tier, "" if it has none yet;
// a session without one is judged as if it were on Terra (build).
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
		case rank > tierRank[base] && top >= upBar:
			return answer.Choice, ruleSwitchUp
		case rank < tierRank[base] && afterToolError:
			return base, ruleNoDownAfterError
		case rank < tierRank[base] && top >= downBar:
			return answer.Choice, ruleSwitchDown
		}
	}
	// unsure: below the bar, unknown label, or JEV failed
	switch current {
	case "":
		return tierBuild, ruleUnsureDefaultTerra
	case tierFollow:
		return tierBuild, ruleUnsureLunaToTerra
	}
	return current, ruleUnsureStay
}

// nextEffort is the effort we MEAN to use (logged only: the request body is not
// changed yet). It is set by Luna -> Terra and kept until the tier changes.
func nextEffort(before route, tier, rule string) string {
	switch {
	case rule == ruleUnsureLunaToTerra:
		return effortMedium
	case tier == before.tier:
		return before.effort
	}
	return ""
}
