package dialog

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"
)

const (
	// TasksID is the identifier for the tasks dialog.
	TasksID = "tasks"

	tasksDialogMaxWidth  = 100
	tasksDialogMaxHeight = 24
)

// Tasks is a dialog listing the session's subagent tasks.
type Tasks struct {
	com   *common.Common
	help  help.Model
	list  *list.FilterableList
	input textinput.Model
	tasks []common.AgentTask

	// confirmStop is the run an open stop confirmation refers to, nil when
	// no confirmation is open.
	confirmStop *stopTarget

	keyMap struct {
		Select      key.Binding
		Next        key.Binding
		Previous    key.Binding
		UpDown      key.Binding
		Stop        key.Binding
		StopNow     key.Binding
		ConfirmStop key.Binding
		CancelStop  key.Binding
		Close       key.Binding
	}
}

// stopTarget identifies the run a stop confirmation was opened for. The
// child session is the identity; the run ID narrows it when one is known.
type stopTarget struct {
	runID          string
	childSessionID string
}

// TaskItem is one task row in the [Tasks] dialog.
type TaskItem struct {
	*list.Versioned
	task      common.AgentTask
	t         *styles.Styles
	nameWidth int
	now       time.Time
	// timing is the timing text the cached render shows; the row only
	// depends on the clock through it.
	timing string

	m       fuzzy.Match
	cache   map[int]string
	focused bool
}

var (
	_ Dialog   = (*Tasks)(nil)
	_ ListItem = (*TaskItem)(nil)
)

// NewTasks creates a new tasks dialog.
func NewTasks(com *common.Common) *Tasks {
	t := &Tasks{com: com}

	h := help.New()
	h.Styles = com.Styles.DialogHelpStyles()
	t.help = h

	t.list = list.NewFilterableList()
	t.list.Focus()

	t.input = textinput.New()
	t.input.SetVirtualCursor(false)
	t.input.Placeholder = "Type to filter"
	t.input.SetStyles(com.Styles.TextInput)
	t.input.Focus()

	t.keyMap.Select = key.NewBinding(
		key.WithKeys("enter", "ctrl+y"),
		key.WithHelp("enter", "focus"),
	)
	t.keyMap.Next = key.NewBinding(
		key.WithKeys("down", "ctrl+n"),
		key.WithHelp("↓", "next item"),
	)
	t.keyMap.Previous = key.NewBinding(
		key.WithKeys("up", "ctrl+p"),
		key.WithHelp("↑", "previous item"),
	)
	t.keyMap.UpDown = key.NewBinding(
		key.WithKeys("up", "down"),
		key.WithHelp("↑/↓", "choose"),
	)
	t.keyMap.Stop = key.NewBinding(
		key.WithKeys("ctrl+x"),
		key.WithHelp("ctrl+x", "stop"),
	)
	t.keyMap.StopNow = key.NewBinding(
		key.WithKeys("ctrl+q"),
		key.WithHelp("ctrl+q", "stop now"),
	)
	t.keyMap.ConfirmStop = key.NewBinding(
		key.WithKeys("y", "enter"),
		key.WithHelp("y", "stop"),
	)
	t.keyMap.CancelStop = key.NewBinding(
		key.WithKeys("n", "esc"),
		key.WithHelp("n", "cancel"),
	)
	closeKey := CloseKey
	closeKey.SetKeys("esc", "alt+esc", "alt+t")
	t.keyMap.Close = closeKey

	return t
}

// ID implements Dialog.
func (t *Tasks) ID() string {
	return TasksID
}

// SetTasks updates the dialog from a snapshot. It no-ops when the snapshot
// is unchanged, so a live update does not move the selection or scroll.
func (t *Tasks) SetTasks(tasks []common.AgentTask, now time.Time) bool {
	if slices.Equal(t.tasks, tasks) {
		return false
	}
	t.tasks = tasks

	var selectedID string
	if item, ok := t.list.SelectedItem().(*TaskItem); ok {
		selectedID = item.ID()
	}
	offsetIdx, offsetLine := t.list.ScrollPosition()

	nameWidth := common.AgentNameWidth(t.com.Styles, tasks)
	items := make([]list.FilterableItem, len(tasks))
	for i, task := range tasks {
		items[i] = &TaskItem{
			Versioned: list.NewVersioned(),
			task:      task,
			t:         t.com.Styles,
			nameWidth: nameWidth,
			now:       now,
			timing:    common.AgentTiming(task, now),
		}
	}
	t.list.SetItems(items...)
	if t.input.Value() != "" {
		// Re-apply the active filter so the restored selection lands in
		// the same filtered order the list is drawing.
		t.list.SetFilter(t.input.Value())
	}

	if selectedID != "" {
		for i, item := range t.list.FilteredItems() {
			if taskItem, ok := item.(*TaskItem); ok && taskItem.ID() == selectedID {
				t.list.SetSelected(i)
				break
			}
		}
	} else {
		t.list.SetSelected(0)
	}
	t.list.RestoreOffset(offsetIdx, offsetLine)
	t.validateStopConfirm()
	return true
}

// validateStopConfirm closes a confirmation that no longer matches the
// selected task, as when the run reported, was reopened, or the selection
// moved.
func (t *Tasks) validateStopConfirm() {
	if t.confirmStop == nil {
		return
	}
	item, ok := t.list.SelectedItem().(*TaskItem)
	if !ok || !stoppableTask(item.task) || !matchesStopTarget(item.task, *t.confirmStop) {
		t.confirmStop = nil
	}
}

// Len returns how many tasks the dialog currently lists.
func (t *Tasks) Len() int {
	return len(t.tasks)
}

// SetNow advances the animation clock without rebuilding the snapshot. A
// row's render is only dropped when its timing text actually changed, which
// is about once a second rather than on every frame.
func (t *Tasks) SetNow(now time.Time) {
	for _, item := range t.list.Items() {
		taskItem, ok := item.(*TaskItem)
		if !ok {
			continue
		}
		taskItem.now = now
		if timing := common.AgentTiming(taskItem.task, now); timing != taskItem.timing {
			taskItem.timing = timing
			taskItem.clearCache()
		}
		if taskItem.task.Running {
			taskItem.Bump()
		}
	}
}

// VisibleTaskIDs returns the child session IDs the dialog can show, plus the
// selected one, so the model can load just their usage.
func (t *Tasks) VisibleTaskIDs() []string {
	seen := make(map[string]bool)
	var ids []string
	add := func(item list.Item) {
		taskItem, ok := item.(*TaskItem)
		if !ok || taskItem.task.ChildSessionID == "" || seen[taskItem.task.ChildSessionID] {
			return
		}
		seen[taskItem.task.ChildSessionID] = true
		ids = append(ids, taskItem.task.ChildSessionID)
	}
	for _, item := range t.list.VisibleItems() {
		add(item)
	}
	add(t.list.SelectedItem())
	return ids
}

// HandleMsg implements [Dialog].
func (t *Tasks) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if t.confirmStop != nil {
			switch {
			case key.Matches(msg, t.keyMap.ConfirmStop):
				return t.confirmStopAction()
			case key.Matches(msg, t.keyMap.CancelStop):
				t.confirmStop = nil
			}
			// Swallow everything else while confirming: the filter must
			// not change and the dialog must not close by accident.
			return nil
		}
		switch {
		case key.Matches(msg, t.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, t.keyMap.Stop):
			return t.beginStop()
		case key.Matches(msg, t.keyMap.StopNow):
			return t.stopAction()
		case key.Matches(msg, t.keyMap.Previous):
			t.list.Focus()
			if t.list.IsSelectedFirst() {
				t.list.SelectLast()
				t.list.ScrollToBottom()
				break
			}
			t.list.SelectPrev()
			t.list.ScrollToSelected()
		case key.Matches(msg, t.keyMap.Next):
			t.list.Focus()
			if t.list.IsSelectedLast() {
				t.list.SelectFirst()
				t.list.ScrollToTop()
				break
			}
			t.list.SelectNext()
			t.list.ScrollToSelected()
		case key.Matches(msg, t.keyMap.Select):
			if item, ok := t.list.SelectedItem().(*TaskItem); ok {
				return ActionFocusTask{Label: item.task.Label, RunID: item.task.RunID}
			}
		default:
			prevValue := t.input.Value()
			var cmd tea.Cmd
			t.input, cmd = t.input.Update(msg)
			if t.input.Value() != prevValue {
				t.list.SetFilter(t.input.Value())
				t.list.ScrollToTop()
				t.list.SetSelected(0)
			}
			return ActionCmd{cmd}
		}
	}
	return nil
}

// stoppableTask reports whether a task is live and its start was
// acknowledged, so asking the backend to stop it can land.
func stoppableTask(task common.AgentTask) bool {
	return task.Running && task.Acked && task.ChildSessionID != ""
}

// matchesStopTarget reports whether task is the run a confirmation names. A
// legacy run without an ID is identified by its child session alone.
func matchesStopTarget(task common.AgentTask, target stopTarget) bool {
	if task.ChildSessionID != target.childSessionID {
		return false
	}
	return target.runID == "" || task.RunID == target.runID
}

// beginStop opens the inline confirmation for the selected task.
func (t *Tasks) beginStop() Action {
	item, ok := t.list.SelectedItem().(*TaskItem)
	if !ok || !stoppableTask(item.task) {
		return nil
	}
	t.confirmStop = &stopTarget{
		runID:          item.task.RunID,
		childSessionID: item.task.ChildSessionID,
	}
	return nil
}

// stopAction stops the selected task immediately, without confirmation.
func (t *Tasks) stopAction() Action {
	item, ok := t.list.SelectedItem().(*TaskItem)
	if !ok || !stoppableTask(item.task) {
		return nil
	}
	return stopTaskAction(item.task)
}

// confirmStopAction stops the run the confirmation was opened for, after
// checking the selection still refers to it.
func (t *Tasks) confirmStopAction() Action {
	target := t.confirmStop
	t.confirmStop = nil
	item, ok := t.list.SelectedItem().(*TaskItem)
	if target == nil || !ok || !stoppableTask(item.task) || !matchesStopTarget(item.task, *target) {
		return nil
	}
	return stopTaskAction(item.task)
}

// stopTaskAction builds the action for one task.
func stopTaskAction(task common.AgentTask) Action {
	return ActionStopTask{
		Label:          task.Label,
		RunID:          task.RunID,
		ChildSessionID: task.ChildSessionID,
	}
}

// Cursor returns the cursor position relative to the dialog.
func (t *Tasks) Cursor() *tea.Cursor {
	return InputCursor(t.com.Styles, t.input.Cursor())
}

// Draw implements [Dialog].
func (t *Tasks) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	sty := t.com.Styles
	width := max(0, min(tasksDialogMaxWidth, area.Dx()-sty.Dialog.View.GetHorizontalBorderSize()))
	height := max(0, min(tasksDialogMaxHeight, area.Dy()-sty.Dialog.View.GetVerticalBorderSize()))
	innerWidth := width - sty.Dialog.View.GetHorizontalFrameSize()
	confirmView := ""
	if t.confirmStop != nil {
		confirmView = sty.Dialog.ListItem.InfoFocused.Render("Stop this task? It keeps its session.")
	}
	confirmHeight := 0
	if confirmView != "" {
		confirmHeight = 1
	}
	heightOffset := sty.Dialog.Title.GetVerticalFrameSize() + titleContentHeight +
		sty.Dialog.InputPrompt.GetVerticalFrameSize() + inputContentHeight +
		confirmHeight +
		sty.Dialog.HelpView.GetVerticalFrameSize() +
		sty.Dialog.View.GetVerticalFrameSize()

	t.input.SetWidth(dialogInputTextWidth(sty, t.input, innerWidth))
	t.list.SetSize(innerWidth, max(0, height-heightOffset))

	rc := NewRenderContext(sty, width)
	rc.Title = "Tasks"
	rc.TitleInfo = t.counts()
	rc.AddPart(sty.Dialog.InputPrompt.Render(t.input.View()))
	if confirmView != "" {
		rc.AddPart(confirmView)
	}

	switch {
	case len(t.tasks) == 0:
		rc.AddPart(sty.Dialog.ListItem.InfoBlurred.Render("No tasks in this session yet."))
	case len(t.list.FilteredItems()) == 0:
		rc.AddPart(sty.Dialog.ListItem.InfoBlurred.Render("No tasks match the filter."))
	default:
		listView := sty.Dialog.List.Height(t.list.Height()).Render(t.list.Render())
		rc.AddPart(listView)
	}
	rc.Help = renderDialogHelp(sty, &t.help, t, innerWidth)

	view := rc.Render()
	cur := t.Cursor()
	DrawCenterCursor(scr, area, view, cur)
	return cur
}

// counts summarizes the tasks by state for the title.
func (t *Tasks) counts() string {
	if len(t.tasks) == 0 {
		return ""
	}
	var running, finished, failed, stopped, interrupted int
	for _, task := range t.tasks {
		if task.Running {
			running++
			continue
		}
		switch task.State {
		case agent.SubagentFailed:
			failed++
		case agent.SubagentStopped:
			stopped++
		case agent.SubagentInterrupted:
			interrupted++
		default:
			finished++
		}
	}
	var parts []string
	add := func(n int, label string) {
		if n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+label)
		}
	}
	add(running, "running")
	add(finished, "finished")
	add(failed, "failed")
	add(stopped, "stopped")
	add(interrupted, "interrupted")
	return strings.Join(parts, " · ")
}

// ShortHelp implements [help.KeyMap].
func (t *Tasks) ShortHelp() []key.Binding {
	if t.confirmStop != nil {
		return []key.Binding{t.keyMap.ConfirmStop, t.keyMap.CancelStop}
	}
	return []key.Binding{t.keyMap.UpDown, t.keyMap.Select, t.keyMap.Stop, t.keyMap.StopNow, t.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (t *Tasks) FullHelp() [][]key.Binding {
	if t.confirmStop != nil {
		return [][]key.Binding{
			{t.keyMap.ConfirmStop, t.keyMap.CancelStop},
		}
	}
	return [][]key.Binding{
		{t.keyMap.Select, t.keyMap.Next, t.keyMap.Previous},
		{t.keyMap.Stop, t.keyMap.StopNow},
		{t.keyMap.Close},
	}
}

// ID returns the task's stable identity for selection preservation.
func (i *TaskItem) ID() string {
	if i.task.RunID != "" {
		return i.task.RunID
	}
	return i.task.Label
}

// Filter returns the value used to filter the item.
func (i *TaskItem) Filter() string {
	return i.task.Label + " " + i.task.Task
}

// SetFocused sets the focus state of the task item.
func (i *TaskItem) SetFocused(focused bool) {
	if i.focused == focused {
		return
	}
	i.focused = focused
	i.clearCache()
	i.Bump()
}

// SetMatch sets the fuzzy match for the task item.
func (i *TaskItem) SetMatch(m fuzzy.Match) {
	if sameFuzzyMatch(i.m, m) {
		return
	}
	i.m = m
	i.clearCache()
	i.Bump()
}

// Render returns the task item's display.
func (i *TaskItem) Render(width int) string {
	if cached, ok := i.cache[width]; ok {
		return cached
	}
	style := i.t.Dialog.NormalItem
	if i.focused {
		style = i.t.Dialog.SelectedItem
	}
	lineWidth := max(0, width-style.GetHorizontalFrameSize())

	row := common.AgentTaskRow(i.t, i.task, lineWidth, i.nameWidth, i.now)
	if task := oneLine(i.task.Task); task != "" {
		task = ansi.Truncate(task, max(0, lineWidth-2), "…")
		factStyle := i.t.Dialog.ListItem.InfoBlurred
		if i.focused {
			factStyle = i.t.Dialog.ListItem.InfoFocused
		}
		row += "\n" + factStyle.Render("  "+task)
	}
	rendered := style.Render(row)
	if i.cache == nil {
		i.cache = make(map[int]string)
	}
	i.cache[width] = rendered
	return rendered
}

func (i *TaskItem) clearCache() {
	i.cache = nil
}

// oneLine flattens text to a single line for a row.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
