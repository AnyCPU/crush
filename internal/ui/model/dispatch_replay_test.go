package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

func replayDispatchItem(t *testing.T, sty *styles.Styles, messageID, callID, label string, refused bool) *chat.AgentToolMessageItem {
	t.Helper()
	input, err := json.Marshal(agent.AgentDispatchParams{Prompt: "go", Label: label})
	require.NoError(t, err)
	call := message.ToolCall{ID: callID, Name: agent.AgentDispatchToolName, Input: string(input), Finished: true}
	result := &message.ToolResult{ToolCallID: callID, Name: agent.AgentDispatchToolName, Content: "started", IsError: refused}
	item, ok := chat.NewToolMessageItem(sty, messageID, call, result, false, "").(*chat.AgentToolMessageItem)
	require.True(t, ok)
	return item
}

// TestReplayDispatchReportsSettlesDeadSubAgents covers reloading a session
// whose subagents are not all running. Only the latest, unreported, live
// dispatch under a label may keep spinning; one cut off when Crush exited, an
// older dispatch under a reused label, and a refused dispatch all settle.
func TestReplayDispatchReportsSettlesDeadSubAgents(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()

	live := replayDispatchItem(t, &sty, "m1", "c1", "live", false)
	dead := replayDispatchItem(t, &sty, "m1", "c2", "dead", false)
	old := replayDispatchItem(t, &sty, "m1", "c3", "reused", false)
	newer := replayDispatchItem(t, &sty, "m2", "c4", "reused", false)
	refused := replayDispatchItem(t, &sty, "m2", "c5", "live", true)

	msgs := []*message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{live.ToolCall(), dead.ToolCall(), old.ToolCall()}},
		{ID: "m2", Role: message.Assistant, Parts: []message.ContentPart{newer.ToolCall(), refused.ToolCall()}},
		{ID: "t2", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c5", Name: agent.AgentDispatchToolName, IsError: true},
		}},
	}
	busy := map[string]bool{"c1": true, "c3": true, "c4": true}

	items := []chat.MessageItem{live, dead, old, newer, refused}
	replayDispatchReports(items, msgs, func(_, callID string) bool { return busy[callID] })

	running := func(item *chat.AgentToolMessageItem) bool {
		status, ok := item.DispatchStatus()
		require.True(t, ok)
		return status.Running
	}
	require.True(t, running(live))
	require.False(t, running(dead), "a dispatch cut off by a restart must stop spinning")
	require.False(t, running(old), "only the latest dispatch under a label can be running")
	require.True(t, running(newer))
	_, ok := refused.DispatchStatus()
	require.False(t, ok, "a refused dispatch never started, so it has no status")
}

// A follow-up that moved the subagent to another model must survive a
// reload: the transcript's latest send wins over the original dispatch.
func TestReplayDispatchAppliesLatestModelSwitch(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	item := replayDispatchItem(t, &sty, "m1", "c1", "moved", false)

	dispatchMeta, err := json.Marshal(agent.AgentDispatchResponseMetadata{
		Label:        "moved",
		RunModel:     "mock/one",
		RunReasoning: "high",
	})
	require.NoError(t, err)
	sendMeta, err := json.Marshal(agent.AgentSendResponseMetadata{
		Label:        "moved",
		Reopened:     true,
		RunModel:     "mock/two",
		RunReasoning: "low",
	})
	require.NoError(t, err)
	item.SetResult(&message.ToolResult{
		ToolCallID: "c1",
		Name:       agent.AgentDispatchToolName,
		Content:    "started",
		Metadata:   string(dispatchMeta),
	})

	msgs := []*message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{item.ToolCall()}},
		{ID: "t1", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{
				ToolCallID: "c1",
				Name:       agent.AgentDispatchToolName,
				Content:    "started",
				Metadata:   string(dispatchMeta),
			},
		}},
		{ID: "t2", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{
				ToolCallID: "c2",
				Name:       agent.AgentSendToolName,
				Metadata:   string(sendMeta),
			},
		}},
	}

	replayDispatchReports([]chat.MessageItem{item}, msgs, func(_, _ string) bool { return false })

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.Equal(t, "mock/two", status.Model)
	require.Equal(t, "low", status.Reasoning)
}

// A live report carries the model and effort the subagent finished on, so
// the sidebar and transcript update without waiting for a reload.
func TestReportUpdatesDispatchRunInfo(t *testing.T) {
	t.Parallel()
	u := newTestUI()
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(item)

	u.markDispatchReported(message.SubAgentReport{
		Label:     "akiko-bugs",
		Model:     "mock/final",
		Reasoning: "max",
	}, time.Now())

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.False(t, status.Running)
	require.Equal(t, "mock/final", status.Model)
	require.Equal(t, "max", status.Reasoning)
}

// A report waits in the prompt queue until the model reads it, but its
// subagent has finished, so seeing it queued stops the dispatch spinner.
func TestQueuedReportSettlesItsDispatch(t *testing.T) {
	pinTTLs(t)
	m := newBusyUI(&countingWorkspace{ready: true})
	warmCaches(m, false)
	item := replayDispatchItem(t, m.com.Styles, "m1", "c1", "akiko-bugs", false)
	other := replayDispatchItem(t, m.com.Styles, "m1", "c2", "sarah-speedy", false)
	m.chat.AppendMessages(item, other)

	report := message.SubAgentReport{Label: "akiko-bugs", Output: "all good"}
	m.applyPromptQueue(promptQueueMsg{forSession: "s1", gen: m.promptQueueGen, prompts: []string{"pw hunter2", report.PromptText()}})

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.False(t, status.Running)
	status, ok = other.DispatchStatus()
	require.True(t, ok)
	require.True(t, status.Running, "only the reported subagent settles")
}

// A report from an earlier run that lands after a reopen must not settle
// the newer run; the matching report still does.
func TestLateReportDoesNotSettleReopenedRun(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(item)

	item.MarkDispatchReportedAt(message.SubAgentReport{
		Label: "akiko-bugs",
		RunID: "child#1",
		State: message.SubAgentReportFinished,
	}, time.Now())
	item.MarkDispatchRunning("child#2")

	u.markDispatchReported(message.SubAgentReport{
		Label:  "akiko-bugs",
		RunID:  "child#1",
		State:  message.SubAgentReportStopped,
		Detail: "late",
	}, time.Now())

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.True(t, status.Running, "the late report settles nothing")
	require.Equal(t, "child#2", status.RunID)
	require.Equal(t, message.SubAgentReportFinished, status.State)

	u.markDispatchReported(message.SubAgentReport{
		Label:  "akiko-bugs",
		RunID:  "child#2",
		State:  message.SubAgentReportFailed,
		Detail: "boom",
	}, time.Now())

	status, _ = item.DispatchStatus()
	require.False(t, status.Running)
	require.Equal(t, message.SubAgentReportFailed, status.State)
	require.Equal(t, "boom", status.Detail)
}

// Replaying a stored transcript recovers the report's state, detail, and
// timestamp, so a reloaded session shows the same rows as the live one.
func TestReplayDispatchReportsAppliesReportState(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := replayDispatchItem(t, &sty, "m1", "c1", "audit", false)
	msgs := []*message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{item.ToolCall()}},
		{ID: "u1", Role: message.User, CreatedAt: 1700000000, Parts: []message.ContentPart{
			message.SubAgentReport{
				Label:  "audit",
				Output: "failed",
				RunID:  "child#1",
				State:  message.SubAgentReportFailed,
				Detail: "boom",
			},
		}},
	}

	replayDispatchReports([]chat.MessageItem{item}, msgs, func(_, _ string) bool { return false })

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.False(t, status.Running)
	require.Equal(t, "child#1", status.RunID)
	require.Equal(t, message.SubAgentReportFailed, status.State)
	require.Equal(t, "boom", status.Detail)
	require.Equal(t, time.Unix(1700000000, 0), status.Finished)
}
