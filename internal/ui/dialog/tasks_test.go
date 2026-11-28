package dialog

import (
	"image"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

func newTasksForTest() *Tasks {
	sty := styles.CharmtonePantera()
	return NewTasks(&common.Common{Styles: &sty})
}

func testTasks() []common.AgentTask {
	return []common.AgentTask{
		{Label: "akiko-bugs", RunID: "r1", ChildSessionID: "c1", State: agent.SubagentFinished, Task: "look\ninto\tit"},
		{Label: "sarah-done", RunID: "r2", ChildSessionID: "c2", State: agent.SubagentFailed, Detail: "boom", Task: "audit"},
		{Label: "betty-live", RunID: "r3", ChildSessionID: "c3", State: agent.SubagentRunning, Running: true, Acked: true, Task: "wait"},
	}
}

func TestTasksSetTasksNoOpsOnEqualSnapshot(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	snapshot := testTasks()
	require.True(t, tasks.SetTasks(snapshot, time.Now()))
	require.False(t, tasks.SetTasks(snapshot, time.Now()), "an equal snapshot changes nothing")
}

func TestTasksSetTasksPreservesSelectionAndOffset(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	snapshot := testTasks()
	tasks.SetTasks(slices.Clone(snapshot), time.Now())
	tasks.Draw(uv.NewScreenBuffer(100, 20), image.Rect(0, 0, 100, 20))

	tasks.list.SetSelected(1)
	tasks.list.RestoreOffset(1, 0)

	snapshot[0].ToolCalls = 4
	require.True(t, tasks.SetTasks(snapshot, time.Now()))

	selected, ok := tasks.list.SelectedItem().(*TaskItem)
	require.True(t, ok)
	require.Equal(t, "r2", selected.ID(), "selection follows its task across a refresh")
	idx, line := tasks.list.ScrollPosition()
	require.Equal(t, 1, idx)
	require.Equal(t, 0, line)
}

func TestTasksAltTClosesDialog(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	action := tasks.HandleMsg(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt})
	_, ok := action.(ActionClose)
	require.True(t, ok)
}

func TestTasksEnterFocusesSelectedTask(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(testTasks(), time.Now())

	action := tasks.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	focus, ok := action.(ActionFocusTask)
	require.True(t, ok)
	require.Equal(t, "akiko-bugs", focus.Label)
	require.Equal(t, "r1", focus.RunID)
}

func TestTasksFilterNarrowsAndHandlesNoMatch(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(testTasks(), time.Now())
	tasks.list.SetFilter("sarah")

	require.Len(t, tasks.list.FilteredItems(), 1)
	tasks.list.SetFilter("nothing-matches")
	require.Empty(t, tasks.list.FilteredItems())
	require.NotPanics(t, func() {
		tasks.Draw(uv.NewScreenBuffer(80, 12), image.Rect(0, 0, 80, 12))
	})
}

func TestTasksSetNowBumpsRunningItems(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	now := time.Now()
	tasks.SetTasks(testTasks(), now)

	items := tasks.list.Items()
	var running *TaskItem
	for _, item := range items {
		taskItem := item.(*TaskItem)
		if taskItem.task.Running {
			running = taskItem
		}
	}
	require.NotNil(t, running)
	_ = running.Render(80)
	version := running.Version()

	tasks.SetNow(now.Add(time.Second))
	require.Greater(t, running.Version(), version, "a running row re-renders on the clock")
	require.Equal(t, now.Add(time.Second), running.now)
}

func TestTasksVisibleTaskIDs(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(testTasks(), time.Now())
	tasks.Draw(uv.NewScreenBuffer(100, 20), image.Rect(0, 0, 100, 20))

	ids := tasks.VisibleTaskIDs()
	require.Contains(t, ids, "c1")
	require.Contains(t, ids, "c2")
}

func TestOneLineFlattensTaskText(t *testing.T) {
	t.Parallel()

	require.Equal(t, "look into it now", oneLine("look\ninto\tit\r\nnow"))
}

func TestTasksEmptyStateDraws(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	require.NotPanics(t, func() {
		tasks.Draw(uv.NewScreenBuffer(80, 12), image.Rect(0, 0, 80, 12))
	})
	require.Equal(t, 0, tasks.Len())
	require.Empty(t, tasks.counts())
}

// stopKey builds a dialog message for a key.
func taskKey(code rune, mod tea.KeyMod) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code, Mod: mod}
}

// runningTask is a single stoppable task.
func runningTask() []common.AgentTask {
	return []common.AgentTask{{
		Label:          "betty-live",
		RunID:          "r3",
		ChildSessionID: "c3",
		State:          agent.SubagentRunning,
		Task:           "wait",
		Running:        true,
		Acked:          true,
	}}
}

func TestTasksCtrlQStopsImmediately(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())

	action := tasks.HandleMsg(taskKey('q', tea.ModCtrl))
	stop, ok := action.(ActionStopTask)
	require.True(t, ok)
	require.Equal(t, "betty-live", stop.Label)
	require.Equal(t, "r3", stop.RunID)
	require.Equal(t, "c3", stop.ChildSessionID)
	require.Nil(t, tasks.confirmStop, "an immediate stop opens no confirmation")
}

func TestTasksCtrlXAsksBeforeStopping(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())

	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))
	require.NotNil(t, tasks.confirmStop, "ctrl+x opens the confirmation")

	action := tasks.HandleMsg(taskKey('y', 0))
	stop, ok := action.(ActionStopTask)
	require.True(t, ok)
	require.Equal(t, "r3", stop.RunID)
	require.Nil(t, tasks.confirmStop, "confirming closes the prompt")
}

func TestTasksConfirmEnterStopsInsteadOfFocusing(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))

	action := tasks.HandleMsg(taskKey(tea.KeyEnter, 0))
	_, ok := action.(ActionStopTask)
	require.True(t, ok, "enter confirms while the prompt is open")
}

func TestTasksConfirmCancelDoesNotClose(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))

	require.Nil(t, tasks.HandleMsg(taskKey(tea.KeyEsc, 0)), "esc cancels, it does not close")
	require.Nil(t, tasks.confirmStop)
}

func TestTasksConfirmSwallowsInput(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))

	require.Nil(t, tasks.HandleMsg(taskKey('j', 0)))
	require.Empty(t, tasks.input.Value(), "the filter is not edited while confirming")
}

func TestTasksStopIgnoredForUnstoppableTasks(t *testing.T) {
	t.Parallel()

	finished := newTasksForTest()
	finished.SetTasks([]common.AgentTask{{
		Label: "done", RunID: "r1", ChildSessionID: "c1",
		State: agent.SubagentFinished,
	}}, time.Now())
	require.Nil(t, finished.HandleMsg(taskKey('q', tea.ModCtrl)))
	require.Nil(t, finished.HandleMsg(taskKey('x', tea.ModCtrl)))
	require.Nil(t, finished.confirmStop)

	unacked := newTasksForTest()
	unacked.SetTasks([]common.AgentTask{{
		Label: "starting", RunID: "r2", ChildSessionID: "c2",
		State: agent.SubagentRunning, Running: true,
	}}, time.Now())
	require.Nil(t, unacked.HandleMsg(taskKey('q', tea.ModCtrl)), "a start that has not landed is not stoppable")
	require.Nil(t, unacked.HandleMsg(taskKey('x', tea.ModCtrl)))
	require.Nil(t, unacked.confirmStop)
}

func TestTasksConfirmClearsWhenRunChanges(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	snapshot := runningTask()
	tasks.SetTasks(snapshot, time.Now())
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))
	require.NotNil(t, tasks.confirmStop)

	require.False(t, tasks.SetTasks(snapshot, time.Now()), "an equal snapshot is a no-op")
	require.NotNil(t, tasks.confirmStop, "an equal snapshot keeps the prompt")

	reopened := slices.Clone(snapshot)
	reopened[0].RunID = "r4"
	require.True(t, tasks.SetTasks(reopened, time.Now()))
	require.Nil(t, tasks.confirmStop, "a different run is not the run the user confirmed")
}

func TestTasksConfirmRendersAtSmallSize(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))

	require.NotPanics(t, func() {
		tasks.Draw(uv.NewScreenBuffer(30, 8), image.Rect(0, 0, 30, 8))
	})
}

func TestTasksHelpFollowsConfirmMode(t *testing.T) {
	t.Parallel()

	tasks := newTasksForTest()
	tasks.SetTasks(runningTask(), time.Now())
	require.Len(t, tasks.ShortHelp(), 5, "normal mode advertises both stop keys")
	require.Nil(t, tasks.HandleMsg(taskKey('x', tea.ModCtrl)))
	require.Len(t, tasks.ShortHelp(), 2, "confirm mode advertises confirm and cancel")
}
