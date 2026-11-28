package model

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestSubAgentRowKeepsElapsedTimeWhenLabelIsLong(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	const width = 32
	row := u.subAgentRow(subAgentView{DispatchStatus: chat.DispatchStatus{
		Label:   "freddy-ysam-redteam-audit-with-a-very-long-tail",
		Running: true,
		Started: time.Now().Add(-42 * time.Second),
	}}, width, true)

	plain := ansi.Strip(row)
	require.LessOrEqual(t, lipgloss.Width(row), width)
	require.Contains(t, plain, "Freddy")
	require.Contains(t, plain, "…")
	require.Regexp(t, `\d+s$`, plain)
}

func TestSubAgentRowLeavesShortLabelWhole(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	plain := ansi.Strip(u.subAgentRow(subAgentView{DispatchStatus: chat.DispatchStatus{Label: "xochitl-porky"}}, 40, true))
	require.Equal(t, "porky", lastWord(plain))
	require.NotContains(t, plain, "done")
	require.NotContains(t, plain, "…")
}

func TestSubAgentRowShowsModelAndEffort(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	const width = 48
	row := u.subAgentRow(subAgentView{
		DispatchStatus: chat.DispatchStatus{
			Label:     "xochitl-porky",
			Model:     "mock/reasoner",
			Reasoning: "high",
		},
		ModelName:     "Mock Reasoner",
		ProviderName:  "Mock",
		ContextWindow: 200_000,
		Usage: childUsage{
			promptTokens:     80_000,
			completionTokens: 4_200,
			cost:             0.12,
		},
		HasUsage: true,
	}, width, true)

	lines := strings.Split(ansi.Strip(row), "\n")
	require.Len(t, lines, 5)
	require.Contains(t, lines[0], "porky")
	require.Equal(t, "  Mock Reasoner", strings.TrimRight(lines[1], " "))
	require.Equal(t, "  via Mock", strings.TrimRight(lines[2], " "))
	require.Equal(t, "  reasoning high", strings.TrimRight(lines[3], " "))
	require.Equal(t, "  42% (84200) $0.12", strings.TrimRight(lines[4], " "))
	for _, line := range lines {
		require.LessOrEqual(t, lipgloss.Width(line), width)
	}
}

func TestSubAgentRowOmitsUnknownRows(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	plain := ansi.Strip(u.subAgentRow(subAgentView{DispatchStatus: chat.DispatchStatus{Label: "xochitl-porky"}}, 40, true))
	require.NotContains(t, plain, "model=")
	require.NotContains(t, plain, "reasoning=")
	require.NotContains(t, plain, "\n")
}

func TestSubAgentRowOmitsPercentageWithoutContextWindow(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	row := ansi.Strip(u.subAgentRow(subAgentView{
		DispatchStatus: chat.DispatchStatus{Label: "xochitl-porky"},
		ModelName:      "Mock Reasoner",
		HasUsage:       true,
		Usage:          childUsage{promptTokens: 80_000, completionTokens: 4_200, cost: 0.12},
	}, 48, true))
	require.Contains(t, row, "  (84200) $0.12")
	require.NotContains(t, row, "%")
}

func TestSubAgentRowCompactHasNoInfoBlock(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	row := ansi.Strip(u.subAgentRow(subAgentView{
		DispatchStatus: chat.DispatchStatus{Label: "xochitl-porky", Reasoning: "high"},
		ModelName:      "Mock Reasoner",
		ProviderName:   "Mock",
		HasUsage:       true,
		Usage:          childUsage{promptTokens: 1, cost: 0.01},
		ContextWindow:  100,
	}, 40, false))
	require.NotContains(t, row, "\n")
	require.NotContains(t, row, "via Mock")
}

func lastWord(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

func TestSubAgentRowOmitsEmptyUsage(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	row := ansi.Strip(u.subAgentRow(subAgentView{
		DispatchStatus: chat.DispatchStatus{Label: "xochitl-porky"},
		ModelName:      "Mock",
		HasUsage:       true,
		ContextWindow:  200_000,
	}, 40, true))

	lines := strings.Split(row, "\n")
	require.Len(t, lines, 2)
	require.Equal(t, "  Mock", strings.TrimRight(lines[1], " "))
	require.NotContains(t, row, "\n  -")
}

// A stopping row says so while it stays active, and keeps the timetable last
// so narrow widths truncate the label rather than the state.
func TestSubAgentRowShowsStopping(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	row := u.subAgentRow(subAgentView{DispatchStatus: chat.DispatchStatus{
		Label:    "xochitl-porky",
		Running:  true,
		Acked:    true,
		Stopping: true,
		Started:  time.Now().Add(-10 * time.Second),
	}}, 48, false)

	plain := ansi.Strip(row)
	require.Contains(t, plain, "stopping")
	require.NotContains(t, plain, "running")
	require.Regexp(t, `\d+s$`, plain)
}
