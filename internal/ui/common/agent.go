package common

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// AgentTask is one subagent row, shared by the Tasks dialog, the sidebar,
// and agent_status output so all three show the same facts.
type AgentTask struct {
	Label          string
	RunID          string
	ChildSessionID string
	State          agent.SubagentState
	Detail         string
	Task           string
	Access         string
	ToolCalls      int
	Started        time.Time
	Finished       time.Time
	// Timing overrides the computed timing, for a backend that already
	// resolved it.
	Timing string

	Model     string
	Reasoning string
	// Display snapshot resolved from config.
	ModelName      string
	ProviderName   string
	ContextWindow  int64
	ContextUsed    int64
	EstimatedUsage bool
	Compacted      bool
	Cost           float64
	HasUsage       bool

	Running bool
	// Acked reports that the backend acknowledged the start. Only an
	// acknowledged run can be stopped.
	Acked bool
	// Stopping reports an accepted stop request still awaiting its report.
	Stopping bool
}

// AgentStateIcon returns the icon for a subagent state.
func AgentStateIcon(sty *styles.Styles, state agent.SubagentState) string {
	switch state {
	case agent.SubagentFinished:
		return sty.Tool.IconSuccess.String()
	case agent.SubagentRunning, agent.SubagentStopping:
		return sty.Tool.IconPending.String()
	case agent.SubagentStopped:
		return sty.Tool.IconCancelled.String()
	default:
		return sty.Tool.IconError.String()
	}
}

// RenderAgentName renders the accented first name apart from the label.
func RenderAgentName(sty *styles.Styles, label string) string {
	first, rest := agent.SubagentDisplayName(label)
	if first == "" {
		return sty.Tool.AgentLabel.Render(rest)
	}
	return sty.Tool.AgentName.Render(first) + " " + sty.Tool.AgentLabel.Render(rest)
}

// AgentAccess normalizes an access string, reading an empty one as read.
func AgentAccess(access string) string {
	access = strings.ToLower(strings.TrimSpace(access))
	if access == "" {
		return "read"
	}
	return access
}

// AgentTiming is the shared timing string for a task.
func AgentTiming(task AgentTask, now time.Time) string {
	if task.Timing != "" {
		return task.Timing
	}
	state := task.State
	if task.Running {
		state = agent.SubagentRunning
	}
	return agent.DispatchTiming(state, task.Started, task.Finished, now)
}

// AgentTaskRow draws one task as an aligned two-line row: state and money
// first, then model, reasoning, and context so a narrow transcript cannot
// truncate them all.
func AgentTaskRow(sty *styles.Styles, task AgentTask, width, nameWidth int, now time.Time) string {
	state := string(task.State)
	switch {
	case task.Stopping:
		state = string(agent.SubagentStopping)
	case task.Running:
		state = string(agent.SubagentRunning)
	}
	if task.Detail != "" {
		state += " (" + task.Detail + ")"
	}
	if timing := AgentTiming(task, now); timing != "" {
		state += " " + timing
	}

	headFacts := []string{state, agentToolCallCount(task.ToolCalls)}
	if AgentAccess(task.Access) == "write" {
		headFacts = append(headFacts, "can write")
	}
	if task.HasUsage {
		headFacts = append(headFacts, FormatSubAgentCost(task.Cost))
	} else if task.Cost > 0 {
		// Old metadata predates HasUsage but still carries cost.
		headFacts = append(headFacts, FormatSubAgentCost(task.Cost))
	}

	name := RenderAgentName(sty, task.Label)
	row := fmt.Sprintf("%s %s  %s",
		AgentStateIcon(sty, task.State),
		name+strings.Repeat(" ", max(0, nameWidth-lipgloss.Width(name))),
		sty.Tool.ParamMain.Render(strings.Join(headFacts, " · ")),
	)
	row = ansi.Truncate(row, width, "…")

	detailFacts := make([]string, 0, 3)
	if model := agentTaskModelFact(task); model != "" {
		detailFacts = append(detailFacts, model)
	}
	if task.Reasoning != "" {
		detailFacts = append(detailFacts, "reasoning "+strings.ToLower(strings.TrimSpace(task.Reasoning)))
	}
	if task.HasUsage {
		detailFacts = append(detailFacts, FormatSubAgentContext(
			task.ContextUsed, task.ContextWindow, task.EstimatedUsage, task.Compacted,
		))
	}
	if len(detailFacts) > 0 {
		detail := "  " + sty.Tool.ParamMain.Render(strings.Join(detailFacts, " · "))
		row += "\n" + ansi.Truncate(detail, width, "…")
	}
	return row
}

// AgentTaskRows draws tasks in order, aligning every name column to the
// widest one.
func AgentTaskRows(sty *styles.Styles, tasks []AgentTask, width int, now time.Time) string {
	nameWidth := 0
	for _, task := range tasks {
		nameWidth = max(nameWidth, lipgloss.Width(RenderAgentName(sty, task.Label)))
	}
	rows := make([]string, len(tasks))
	for i, task := range tasks {
		rows[i] = AgentTaskRow(sty, task, width, nameWidth, now)
	}
	return strings.Join(rows, "\n")
}

// agentTaskModelFact renders a task's display model and provider, falling
// back to the raw reference for old metadata.
func agentTaskModelFact(task AgentTask) string {
	name := task.ModelName
	if name == "" {
		return task.Model
	}
	if task.ProviderName != "" {
		return name + " via " + task.ProviderName
	}
	return name
}

func agentToolCallCount(n int) string {
	if n == 1 {
		return "1 tool call"
	}
	return fmt.Sprintf("%d tool calls", n)
}
