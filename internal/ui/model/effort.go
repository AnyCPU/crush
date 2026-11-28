package model

import "slices"

// nextReasoningEffortLevel returns the level after current in levels,
// wrapping around. current and defaultLevel are only honored when the model
// advertises them, matching the start value resolved by
// config.EffectiveReasoningEffort; otherwise the first level is selected. It
// returns "" when there are no levels.
func nextReasoningEffortLevel(levels []string, current, defaultLevel string) string {
	if len(levels) == 0 {
		return ""
	}

	effective := ""
	switch {
	case current != "" && slices.Contains(levels, current):
		effective = current
	case defaultLevel != "" && slices.Contains(levels, defaultLevel):
		effective = defaultLevel
	}
	if effective == "" {
		return levels[0]
	}

	idx := slices.Index(levels, effective)
	return levels[(idx+1)%len(levels)]
}
