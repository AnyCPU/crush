package common

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestAgentStateIconCoversEveryState(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	for _, state := range []agent.SubagentState{
		agent.SubagentRunning,
		agent.SubagentStopping,
		agent.SubagentFinished,
		agent.SubagentFailed,
		agent.SubagentStopped,
		agent.SubagentInterrupted,
	} {
		require.NotEmpty(t, AgentStateIcon(&sty, state), string(state))
	}
}

func TestAgentTaskRowShowsFacts(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	now := time.Unix(1700000000, 0)
	row := ansi.Strip(AgentTaskRow(&sty, AgentTask{
		Label:          "akiko-bugs",
		State:          agent.SubagentRunning,
		Running:        true,
		ToolCalls:      3,
		Access:         "write",
		Started:        now.Add(-2 * time.Minute),
		ModelName:      "Reasoner",
		ProviderName:   "Mock",
		Reasoning:      "high",
		ContextUsed:    20_000,
		ContextWindow:  100_000,
		HasUsage:       true,
		EstimatedUsage: true,
		Cost:           0.42,
	}, 120, 20, now))

	require.Contains(t, row, "running")
	require.Contains(t, row, "for 2m")
	require.Contains(t, row, "3 tool calls")
	require.Contains(t, row, "can write")
	require.Contains(t, row, "$0.42")
	require.Contains(t, row, "Reasoner via Mock")
	require.Contains(t, row, "reasoning high")
	require.Contains(t, row, "~20%")
}

func TestAgentTaskRowOmitsMissingUsage(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	row := ansi.Strip(AgentTaskRow(&sty, AgentTask{
		Label: "betty-audit",
		State: agent.SubagentFinished,
	}, 100, 20, time.Now()))

	require.NotContains(t, row, "$")
	require.NotContains(t, row, "%")
}

func TestAgentTaskRowClampsNarrowWidth(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	for _, width := range []int{1, 8, 20} {
		row := AgentTaskRow(&sty, AgentTask{
			Label: "akiko-bugs",
			State: agent.SubagentFinished,
		}, width, 20, time.Now())
		for _, line := range strings.Split(ansi.Strip(row), "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), width)
		}
	}
}

func TestAgentTaskRowsAlignNames(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	now := time.Now()
	rows := strings.Split(ansi.Strip(AgentTaskRows(&sty, []AgentTask{
		{Label: "a", State: agent.SubagentFinished, Finished: now},
		{Label: "a-much-longer-label", State: agent.SubagentFinished, Finished: now},
	}, 120, now)), "\n")

	require.Len(t, rows, 2)
	require.Equal(t,
		strings.Index(rows[0], "finished"),
		strings.Index(rows[1], "finished"),
		"the state column starts at the same place on both rows")
}

// A stopping task reads as stopping, not running, and keeps its elapsed
// time until the report lands.
func TestAgentTaskRowShowsStopping(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	now := time.Unix(1700000000, 0)
	row := ansi.Strip(AgentTaskRow(&sty, AgentTask{
		Label:     "akiko-bugs",
		State:     agent.SubagentStopping,
		Running:   true,
		Acked:     true,
		Stopping:  true,
		ToolCalls: 1,
		Started:   now.Add(-90 * time.Second),
	}, 120, 20, now))

	require.Contains(t, row, "stopping")
	require.NotContains(t, row, "running")
	require.Contains(t, row, "for 1m30s")
}
