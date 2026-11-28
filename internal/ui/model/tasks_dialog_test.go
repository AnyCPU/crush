package model

import (
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

// tasksTestWorkspace serves the few workspace methods the tasks paths need.
type tasksTestWorkspace struct {
	workspace.Workspace
	cancelled []string
	cancelErr error
}

func (w *tasksTestWorkspace) AgentCancel(sessionID string) error {
	w.cancelled = append(w.cancelled, sessionID)
	return w.cancelErr
}

func (w *tasksTestWorkspace) Config() *config.Config         { return nil }
func (w *tasksTestWorkspace) WorkingDir() string             { return "/tmp" }
func (w *tasksTestWorkspace) AgentIsReady() bool             { return true }
func (w *tasksTestWorkspace) AgentIsBusy() bool              { return false }
func (w *tasksTestWorkspace) AgentIsSessionBusy(string) bool { return false }

func (w *tasksTestWorkspace) CreateAgentToolSessionID(messageID, toolCallID string) string {
	return messageID + "$$" + toolCallID
}

func newTasksTestUI() *UI {
	u := newTestUI()
	u.com.Workspace = &tasksTestWorkspace{}
	u.dialog = dialog.NewOverlay()
	u.session = &session.Session{ID: "s1"}
	return u
}

func TestSyncTasksDialogIsRevisionGated(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	tasks := dialog.NewTasks(u.com)
	u.dialog.OpenDialog(tasks)

	first := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(first)
	u.tasks.bump()

	_ = u.syncTasksDialog()
	require.Equal(t, 1, tasks.Len())
	require.Equal(t, u.tasks.revision, u.tasks.synced)

	second := replayDispatchItem(t, u.com.Styles, "m2", "c2", "sarah-speedy", false)
	u.chat.AppendMessages(second)
	_ = u.syncTasksDialog()
	require.Equal(t, 1, tasks.Len(), "no revision bump, no sync")

	u.tasks.bump()
	_ = u.syncTasksDialog()
	require.Equal(t, 2, tasks.Len())
}

func TestFocusTaskSelectsMatchingRun(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	first := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	first.SetResult(&message.ToolResult{ToolCallID: "c1", Metadata: `{"label":"akiko-bugs","run_id":"r1"}`})
	second := replayDispatchItem(t, u.com.Styles, "m2", "c2", "akiko-bugs", false)
	second.SetResult(&message.ToolResult{ToolCallID: "c2", Metadata: `{"label":"akiko-bugs","run_id":"r2"}`})
	u.chat.AppendMessages(first, second)
	u.chat.Focus()

	u.focusTask("akiko-bugs", "r1")
	require.Equal(t, 0, u.chat.Selected(), "the named run is selected")
	require.False(t, u.chat.Follow(), "a jump pauses follow")
}

// A report lands on a user message; when the reader is scrolled away it must
// not yank the transcript to the bottom.
func TestSubAgentReportDoesNotScrollWhenNotFollowing(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	u.chat.ScrollToTop()
	require.False(t, u.chat.Follow())

	u.appendSessionMessage(message.Message{
		ID:        "u1",
		Role:      message.User,
		SessionID: "s1",
		CreatedAt: time.Now().Unix(),
		Parts:     []message.ContentPart{message.SubAgentReport{Label: "akiko-bugs", Output: "done"}},
	})

	require.False(t, u.chat.Follow(), "a report keeps the reader where they were")
}

func TestEnsureAnimatingUnfreezesForRunningSubAgents(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.animClock.frozen = true
	u.subAgentsRunning = 1

	require.NotNil(t, u.ensureAnimating())
	require.False(t, u.animClock.frozen, "a running subagent keeps the clock alive")
}

// taskWS returns the tasks test workspace behind a UI.
func taskWS(u *UI) *tasksTestWorkspace {
	return u.com.Workspace.(*tasksTestWorkspace)
}

// drainCmds executes a command tree, collecting the messages of every leaf.
func drainCmds(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	var msgs []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, cc := range msg {
				walk(cc)
			}
		case nil:
		default:
			msgs = append(msgs, msg)
		}
	}
	walk(cmd)
	return msgs
}

// runItem adds a dispatch item with the given run ID to the UI's chat.
func runItem(t *testing.T, u *UI, messageID, callID, label, runID string) *chat.AgentToolMessageItem {
	t.Helper()
	item := replayDispatchItem(t, u.com.Styles, messageID, callID, label, false)
	if runID != "" {
		item.SetResult(&message.ToolResult{
			ToolCallID: callID,
			Metadata:   `{"label":"` + label + `","run_id":"` + runID + `"}`,
		})
	}
	u.chat.AppendMessages(item)
	return item
}

func dispatchStatusOf(t *testing.T, item chat.DispatchItem) chat.DispatchStatus {
	t.Helper()
	status, ok := item.DispatchStatus()
	require.True(t, ok)
	return status
}

func TestStopTaskMarksStoppingAndCancelsExactRun(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := runItem(t, u, "m1", "c1", "akiko-bugs", "r1")

	cmd := u.stopTask(dialog.ActionStopTask{
		Label:          "akiko-bugs",
		RunID:          "r1",
		ChildSessionID: "m1$$c1",
	})
	require.NotNil(t, cmd)
	require.True(t, dispatchStatusOf(t, item).Stopping)
	drainCmds(t, cmd)
	require.Equal(t, []string{"m1$$c1"}, taskWS(u).cancelled)
}

func TestStopTaskIgnoresAnotherRun(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := runItem(t, u, "m1", "c1", "akiko-bugs", "r2")

	cmd := u.stopTask(dialog.ActionStopTask{
		Label:          "akiko-bugs",
		RunID:          "r1",
		ChildSessionID: "m1$$c1",
	})
	require.Nil(t, cmd, "a stale run ID must not stop the newer run")
	require.False(t, dispatchStatusOf(t, item).Stopping)
	require.Empty(t, taskWS(u).cancelled)
}

func TestStopTaskRequiresAckedStart(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	// replayDispatchItem carries a result, so strip it to model a row that
	// exists only from its streamed call.
	item.SetResult(nil)
	u.chat.AppendMessages(item)

	cmd := u.stopTask(dialog.ActionStopTask{
		Label:          "akiko-bugs",
		ChildSessionID: "m1$$c1",
	})
	require.Nil(t, cmd, "a start that has not landed cannot be stopped")
	require.Empty(t, taskWS(u).cancelled)
}

func TestStopTaskRejectsEmptyChildSession(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	runItem(t, u, "m1", "c1", "akiko-bugs", "r1")

	require.Nil(t, u.stopTask(dialog.ActionStopTask{Label: "akiko-bugs", RunID: "r1"}))
	require.Empty(t, taskWS(u).cancelled)
}

func TestStopTaskLegacyRunMatchesByChildSession(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := runItem(t, u, "m1", "c1", "akiko-bugs", "")

	cmd := u.stopTask(dialog.ActionStopTask{
		Label:          "akiko-bugs",
		ChildSessionID: "m1$$c1",
	})
	require.NotNil(t, cmd)
	require.True(t, dispatchStatusOf(t, item).Stopping)
	drainCmds(t, cmd)
	require.Equal(t, []string{"m1$$c1"}, taskWS(u).cancelled)
}

func TestStopTaskErrorClearsStopping(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := runItem(t, u, "m1", "c1", "akiko-bugs", "r1")
	taskWS(u).cancelErr = errors.New("server down")

	cmd := u.stopTask(dialog.ActionStopTask{
		Label:          "akiko-bugs",
		RunID:          "r1",
		ChildSessionID: "m1$$c1",
	})
	require.NotNil(t, cmd)
	require.True(t, dispatchStatusOf(t, item).Stopping)

	var failure tea.Msg
	for _, msg := range drainCmds(t, cmd) {
		if _, ok := msg.(stopTaskErrMsg); ok {
			failure = msg
		}
	}
	require.NotNil(t, failure, "the cancel error comes back to the update loop")

	_, _ = u.Update(failure)
	require.False(t, dispatchStatusOf(t, item).Stopping, "a failed stop clears the optimistic state")
}

func TestTaskSnapshotCarriesStopping(t *testing.T) {
	t.Parallel()

	u := newTasksTestUI()
	item := runItem(t, u, "m1", "c1", "akiko-bugs", "r1")
	require.True(t, item.MarkDispatchStopping())
	u.tasks.bump()

	var found bool
	for _, task := range u.taskSnapshot() {
		if task.RunID != "r1" {
			continue
		}
		found = true
		require.True(t, task.Stopping)
		require.True(t, task.Running, "a stopping task is still active")
		require.True(t, task.Acked)
		require.Equal(t, agent.SubagentStopping, task.State)
	}
	require.True(t, found)
}
