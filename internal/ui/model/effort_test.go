package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNextReasoningEffortLevel(t *testing.T) {
	t.Parallel()

	levels := []string{"low", "medium", "high"}

	tests := []struct {
		name         string
		levels       []string
		current      string
		defaultLevel string
		want         string
	}{
		{name: "advances", levels: levels, current: "low", want: "medium"},
		{name: "wraps", levels: levels, current: "high", want: "low"},
		{name: "empty current uses default", levels: levels, defaultLevel: "medium", want: "high"},
		{name: "unknown current uses default", levels: levels, current: "ultra", defaultLevel: "medium", want: "high"},
		{name: "unknown current and default starts at first", levels: levels, current: "ultra", defaultLevel: "nope", want: "low"},
		{name: "single level stays put", levels: []string{"high"}, current: "high", want: "high"},
		{name: "nil levels returns empty", levels: nil, current: "low", want: ""},
		{name: "empty levels returns empty", levels: []string{}, current: "low", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, nextReasoningEffortLevel(tt.levels, tt.current, tt.defaultLevel))
		})
	}
}
