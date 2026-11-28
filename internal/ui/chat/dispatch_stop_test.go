package chat

import (
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

// stopStatus reads the dispatch status of an item.
func stopStatus(t *testing.T, item DispatchItem) DispatchStatus {
	t.Helper()
	status, ok := item.DispatchStatus()
	require.True(t, ok)
	return status
}

// A row shows up as soon as the streamed tool input names a label, which can
// be before the backend registered the run. Only an acknowledged start is
// safe to stop.
func TestMarkDispatchStoppingRequiresAckedStart(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-1", message.ToolCall{
		ID:       "call-1",
		Name:     agent.AgentDispatchToolName,
		Input:    `{"prompt":"look","label":"audit"}`,
		Finished: true,
	}, nil, false, "/tmp").(*AgentToolMessageItem)

	status := stopStatus(t, item)
	require.True(t, status.Running, "the row looks running before the result lands")
	require.False(t, status.Acked)
	require.False(t, item.MarkDispatchStopping(), "an unacknowledged start cannot be stopped")
	require.False(t, stopStatus(t, item).Stopping)
}

func TestMarkDispatchStoppingSetsAndClears(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	require.True(t, dispatch.MarkDispatchStopping())

	status := stopStatus(t, dispatch)
	require.True(t, status.Stopping)
	require.True(t, status.Running, "the run stays live until its report")
	require.True(t, status.Acked)
	require.True(t, dispatch.MarkDispatchStopping(), "a repeated request is accepted")

	dispatch.MarkDispatchReportedAt(message.SubAgentReport{
		Label:  "audit",
		State:  message.SubAgentReportStopped,
		Detail: "cancelled by the user",
	}, time.Now())
	status = stopStatus(t, dispatch)
	require.False(t, status.Stopping)
	require.False(t, status.Running)
	require.Equal(t, message.SubAgentReportStopped, status.State)
	require.Equal(t, "cancelled by the user", status.Detail)
}

// A reopen clears a stop request even when no report was recorded, which is
// exactly the lost-report case.
func TestMarkDispatchRunningClearsStoppingWithoutReport(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	require.True(t, dispatch.MarkDispatchStopping())
	require.True(t, stopStatus(t, dispatch).Stopping)

	dispatch.MarkDispatchRunning("")
	require.False(t, stopStatus(t, dispatch).Stopping, "a reopen clears a lost stop")
	require.True(t, stopStatus(t, dispatch).Running)
}

func TestUnmarkDispatchStoppingClears(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	require.True(t, dispatch.MarkDispatchStopping())
	dispatch.UnmarkDispatchStopping()
	require.False(t, stopStatus(t, dispatch).Stopping)
}

// The display window bounds how long a stop request is shown, so a lost
// report cannot strand the row.
func TestDispatchStoppingExpires(t *testing.T) {
	t.Parallel()

	dispatch := dispatchItem(t)
	require.True(t, dispatch.MarkDispatchStopping())
	dispatch.stopRequestedAt = time.Now().Add(-stopTimeout - time.Second)
	require.False(t, stopStatus(t, dispatch).Stopping, "an expired request reverts to running")
	require.True(t, stopStatus(t, dispatch).Running)
}

func TestMarkDispatchStoppingIgnoresSettledAndCanceled(t *testing.T) {
	t.Parallel()

	reported := dispatchItem(t)
	reported.MarkDispatchReported()
	require.False(t, reported.MarkDispatchStopping(), "a reported run is over")

	canceled := dispatchItem(t)
	canceled.SetStatus(ToolStatusCanceled)
	require.False(t, canceled.MarkDispatchStopping(), "a cancelled item has no live run")
}

func TestBackgroundedAgenticFetchCanBeStopped(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	item := NewAgenticFetchToolMessageItem(&sty, message.ToolCall{
		ID:       "call-1",
		Name:     "agentic_fetch",
		Input:    `{"prompt":"find the changelog"}`,
		Finished: true,
	}, nil, false)
	item.SetResult(&message.ToolResult{
		ToolCallID: "call-1",
		Content:    "moved to the background",
		Metadata:   `{"label":"search-1","backgrounded":true,"task":"find the changelog","access":"read","run_id":"child#1"}`,
	})

	require.True(t, item.MarkDispatchStopping())
	status := stopStatus(t, item)
	require.True(t, status.Stopping)
	require.True(t, status.Running)

	item.MarkDispatchReportedAt(message.SubAgentReport{
		Label: "search-1",
		RunID: "child#1",
		State: message.SubAgentReportStopped,
	}, time.Now())
	require.False(t, stopStatus(t, item).Stopping)
}
