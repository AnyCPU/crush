package chat

import (
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

func dispatchItem(t *testing.T) *AgentToolMessageItem {
	t.Helper()
	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID:       "call-1",
		Name:     agent.AgentDispatchToolName,
		Input:    `{"prompt":"look into it","label":"audit"}`,
		Finished: true,
	}, &message.ToolResult{
		ToolCallID: "call-1",
		Content:    "Started subagent \"audit\".",
	}, false, "/tmp")

	dispatch, ok := item.(*AgentToolMessageItem)
	require.True(t, ok)
	require.Equal(t, "audit", dispatch.DispatchLabel())
	return dispatch
}

func running(t *testing.T, dispatch DispatchItem) bool {
	t.Helper()
	status, ok := dispatch.DispatchStatus()
	require.True(t, ok)
	return status.Running
}

// A dispatch call is answered the moment its subagent starts, so the
// presence of a result says nothing about whether the work is done. Judging
// it by the result alone leaves a finished subagent looking like it is
// still running after the session is reopened.
func TestDispatchRunsUntilItReports(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	require.True(t, running(t, dispatch), "a launched subagent has not answered yet")
	require.True(t, dispatch.Spinning())

	dispatch.MarkDispatchReported()
	require.False(t, running(t, dispatch), "the report settles it")
	require.False(t, dispatch.Spinning())
}

// The plain agent tool is not a dispatch, so it carries no dispatch status.
func TestSyncAgentToolHasNoDispatchStatus(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID: "call-1", Name: agent.AgentToolName, Input: `{"prompt":"go"}`, Finished: true,
	}, &message.ToolResult{ToolCallID: "call-1", Content: "done"}, false, "/tmp")

	_, ok := item.(*AgentToolMessageItem).DispatchStatus()
	require.False(t, ok)
}

func TestDispatchCancelledIsSettled(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	dispatch.SetStatus(ToolStatusCanceled)
	require.False(t, running(t, dispatch), "a cancelled dispatch is settled")
}

// A refused dispatch never started a subagent, so it has no status to show.
func TestRefusedDispatchHasNoStatus(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID:       "call-1",
		Name:     agent.AgentDispatchToolName,
		Input:    `{"prompt":"look","label":"audit"}`,
		Finished: true,
	}, &message.ToolResult{ToolCallID: "call-1", Content: "unknown model", IsError: true}, false, "/tmp")
	_, ok := item.(*AgentToolMessageItem).DispatchStatus()
	require.False(t, ok)
}

// A blocking agent call that moved to the background is a subagent from
// then on: it keeps spinning until its report, and the sidebar lists it.
func TestBackgroundedAgentCallIsADispatch(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID: "call-1", Name: agent.AgentToolName, Input: `{"prompt":"long"}`, Finished: true,
	}, nil, false, "/tmp").(*AgentToolMessageItem)
	_, ok := item.DispatchStatus()
	require.False(t, ok, "a blocking call is not a dispatch")

	item.SetResult(&message.ToolResult{
		ToolCallID: "call-1",
		Content:    "moved to the background",
		Metadata:   `{"label":"sofia-agent-123456","backgrounded":true,"run_model":"mock/reasoner","run_reasoning":"high"}`,
	})
	require.Equal(t, "sofia-agent-123456", item.DispatchLabel())
	require.True(t, running(t, item))
	require.True(t, item.Spinning())
	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.Equal(t, "mock/reasoner", status.Model)
	require.Equal(t, "high", status.Reasoning)

	item.MarkDispatchReported()
	require.False(t, running(t, item))
}

// A dispatch result names the original run; a follow-up that switches models
// overrides it, and an empty override must not erase it.
func TestSetRunInfoOverridesDispatchResult(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID: "call-1", Name: agent.AgentDispatchToolName, Input: `{"prompt":"look","label":"audit"}`, Finished: true,
	}, &message.ToolResult{
		ToolCallID: "call-1",
		Content:    "started",
		Metadata:   `{"label":"audit","run_model":"mock/original","run_reasoning":"low"}`,
	}, false, "/tmp").(*AgentToolMessageItem)

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.Equal(t, "mock/original", status.Model)
	require.Equal(t, "low", status.Reasoning)

	item.SetRunInfo("", "")
	status, _ = item.DispatchStatus()
	require.Equal(t, "mock/original", status.Model, "an empty reopen keeps the original model")

	item.SetRunInfo("mock/new", "max")
	status, _ = item.DispatchStatus()
	require.Equal(t, "mock/new", status.Model)
	require.Equal(t, "max", status.Reasoning)
}

// A dispatch row carries the task, access, run identity, and tool-call count
// the Tasks dialog and sidebar show.
func TestDispatchStatusCarriesTaskAndRunIdentity(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID:       "call-1",
		Name:     agent.AgentDispatchToolName,
		Input:    `{"prompt":"look into it","label":"audit","access":"write"}`,
		Finished: true,
	}, &message.ToolResult{
		ToolCallID: "call-1",
		Content:    "started",
		Metadata:   `{"label":"audit","run_id":"child#1","run_model":"mock/reasoner","run_reasoning":"high"}`,
	}, false, "/tmp").(*AgentToolMessageItem)

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.Equal(t, "audit", status.Label)
	require.Equal(t, "child#1", status.RunID)
	require.Equal(t, "look into it", status.Task)
	require.Equal(t, "write", status.Access)
	require.Equal(t, message.SubAgentReportFinished, status.State)
	require.Zero(t, status.ToolCalls)

	item.AddNestedTool(NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID: "nested-1", Name: "bash", Input: `{"command":"ls"}`, Finished: true,
	}, &message.ToolResult{ToolCallID: "nested-1", Content: "ok"}, false, "/tmp"))
	status, _ = item.DispatchStatus()
	require.Equal(t, 1, status.ToolCalls)
}

// A report records its state, detail, and timestamp; reopening clears them.
func TestDispatchReportStateAndReopen(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	at := time.Unix(1700000000, 0)
	dispatch.MarkDispatchReportedAt(message.SubAgentReport{
		Label:  "audit",
		RunID:  "child#2",
		State:  message.SubAgentReportFailed,
		Detail: "boom",
	}, at)

	status, _ := dispatch.DispatchStatus()
	require.False(t, status.Running)
	require.Equal(t, "child#2", status.RunID)
	require.Equal(t, message.SubAgentReportFailed, status.State)
	require.Equal(t, "boom", status.Detail)
	require.Equal(t, at, status.Finished)

	dispatch.MarkDispatchRunning("child#3")
	status, _ = dispatch.DispatchStatus()
	require.True(t, status.Running)
	require.Equal(t, "child#3", status.RunID)
	require.Equal(t, message.SubAgentReportFinished, status.State)
	require.Empty(t, status.Detail)
	require.True(t, status.Finished.IsZero())
}

// A backgrounded agentic_fetch is a dispatch row like any other.
func TestBackgroundedAgenticFetchIsADispatch(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := NewAgenticFetchToolMessageItem(&sty, message.ToolCall{
		ID:       "call-1",
		Name:     "agentic_fetch",
		Input:    `{"prompt":"find the changelog"}`,
		Finished: true,
	}, nil, false)

	_, ok := item.DispatchStatus()
	require.False(t, ok, "a blocking fetch is not a dispatch")

	item.SetResult(&message.ToolResult{
		ToolCallID: "call-1",
		Content:    "moved to the background",
		Metadata:   `{"label":"search-1","backgrounded":true,"task":"find the changelog","access":"read","run_id":"child#1","run_model":"mock/reasoner","run_reasoning":"high"}`,
	})

	status, ok := item.DispatchStatus()
	require.True(t, ok)
	require.Equal(t, "search-1", status.Label)
	require.Equal(t, "child#1", status.RunID)
	require.Equal(t, "find the changelog", status.Task)
	require.Equal(t, "read", status.Access)
	require.Equal(t, "mock/reasoner", status.Model)
	require.Equal(t, "high", status.Reasoning)
	require.True(t, status.Running)

	item.MarkDispatchReportedAt(message.SubAgentReport{
		Label: "search-1",
		State: message.SubAgentReportFinished,
	}, time.Now())
	require.False(t, running(t, item))
}
