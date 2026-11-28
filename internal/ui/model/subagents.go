package model

import (
	"context"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/anim"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/x/ansi"
)

// subAgentSpinnerFrames animates the running marker. The sidebar is rebuilt
// on every animation tick while a dispatch item is spinning, so deriving the
// frame from the clock is enough to make it move without its own ticker.
var subAgentSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// subAgentSpinner returns the frame for the given moment.
func subAgentSpinner(now time.Time) string {
	return subAgentSpinnerFrames[spinnerFrameIndex(now)]
}

// spinnerFrameIndex returns the index into subAgentSpinnerFrames for the
// given moment. The glyph period is a whole number of animation frames so
// every glyph holds equally long.
func spinnerFrameIndex(now time.Time) int {
	frameEvery := 2 * anim.FrameInterval()
	return int((now.UnixNano() / int64(frameEvery)) % int64(len(subAgentSpinnerFrames)))
}

// subAgentIdleRetention is how long a finished subagent stays in the
// sidebar. Without it the section only ever grows, since every dispatch
// leaves a row behind for the rest of the session. A retired subagent is
// hidden, not gone: agent_send can still reach it.
const subAgentIdleRetention = 5 * time.Minute

// maxChildSessionFetches bounds the child-session probes a single reload
// starts, so a long session cannot turn one screen load into a request storm.
const maxChildSessionFetches = 20

// childUsage is the small slice of a subagent's session the sidebar needs.
// Storing the whole session would retain todos and unrelated fields.
type childUsage struct {
	promptTokens     int64
	completionTokens int64
	cost             float64
	estimated        bool
	compacted        bool
}

func (u childUsage) contextUsed() int64 {
	return u.promptTokens + u.completionTokens
}

func childUsageFrom(s session.Session) childUsage {
	return childUsage{
		promptTokens:     s.PromptTokens,
		completionTokens: s.CompletionTokens,
		cost:             s.Cost,
		estimated:        s.EstimatedUsage,
		compacted:        s.SummaryMessageID != "",
	}
}

// childSessionUsageMsg carries a fetched child session's usage back to the
// update loop. Generation and epoch discard results that raced a reload or a
// newer session event.
type childSessionUsageMsg struct {
	parentID   string
	childID    string
	generation uint64
	epoch      uint64
	usage      childUsage
	err        error
}

// subAgentView is one sidebar row: the transcript's dispatch status plus the
// child session's usage and the model display names resolved for it.
type subAgentView struct {
	chat.DispatchStatus
	ChildSessionID string
	ModelName      string
	ProviderName   string
	ContextWindow  int64
	Usage          childUsage
	HasUsage       bool
}

// taskEntry is one subagent run as the task index stores it.
type taskEntry struct {
	chat.DispatchStatus
	ChildSessionID string
}

// taskIndex caches the session's subagent runs, keyed by label so a reused
// label keeps only its newest run. The revision advances on any task-relevant
// change; readers rebuild only when it moved, so a token stream never costs a
// transcript scan.
type taskIndex struct {
	entries        map[string]taskEntry
	byChildSession map[string]string
	inFlight       map[string]bool
	revision       uint64
	built          uint64
	synced         uint64
}

// bump marks the index stale without touching its contents.
func (i *taskIndex) bump() { i.revision++ }

func (i *taskIndex) reset() {
	i.entries = nil
	i.byChildSession = nil
	i.inFlight = nil
	i.built = 0
	i.revision++
}

// taskTool reports whether a tool call or result changes a task row.
func taskTool(name string) bool {
	switch name {
	case agent.AgentDispatchToolName, agent.AgentToolName,
		agent.AgentSendToolName, agent.AgentStopToolName,
		tools.AgenticFetchToolName:
		return true
	}
	return false
}

// messageTouchesTasks reports whether a message carries anything the task
// index cares about; content-only updates are ignored.
func messageTouchesTasks(msg message.Message) bool {
	for _, part := range msg.Parts {
		switch p := part.(type) {
		case message.ToolCall:
			if taskTool(p.Name) {
				return true
			}
		case message.ToolResult:
			if taskTool(p.Name) {
				return true
			}
		case message.SubAgentReport:
			return true
		}
	}
	return false
}

// ensureTaskIndex rebuilds the index when a task-relevant change landed.
func (m *UI) ensureTaskIndex() {
	if m.tasks.entries != nil && m.tasks.built == m.tasks.revision {
		return
	}
	entries := make(map[string]taskEntry, m.chat.Len())
	byChild := make(map[string]string)
	for i := range m.chat.Len() {
		item, ok := m.chat.MessageItemAt(i).(chat.DispatchItem)
		if !ok {
			continue
		}
		status, ok := item.DispatchStatus()
		if !ok {
			continue
		}
		childID := m.childSessionID(item)
		entries[status.Label] = taskEntry{DispatchStatus: status, ChildSessionID: childID}
		if childID != "" {
			byChild[childID] = status.Label
		}
	}
	m.tasks.entries = entries
	m.tasks.byChildSession = byChild
	m.tasks.built = m.tasks.revision
}

// taskViews returns every task in the session, running first and then newest
// finished, with usage and model names resolved for display.
func (m *UI) taskViews() []subAgentView {
	m.ensureTaskIndex()
	views := make([]subAgentView, 0, len(m.tasks.entries))
	for _, entry := range m.tasks.entries {
		view := subAgentView{
			DispatchStatus: entry.DispatchStatus,
			ChildSessionID: entry.ChildSessionID,
		}
		if usage, ok := m.childSessions[view.ChildSessionID]; ok {
			view.Usage = usage
			view.HasUsage = true
		}
		if m.com != nil && m.com.Workspace != nil {
			view.ModelName, view.ProviderName, view.ContextWindow = subAgentModelInfo(m.com.Config(), entry.Model)
		}
		views = append(views, view)
	}
	slices.SortStableFunc(views, func(a, b subAgentView) int {
		if a.Running != b.Running {
			if a.Running {
				return -1
			}
			return 1
		}
		at, bt := a.Finished, b.Finished
		if at.IsZero() {
			at = a.Started
		}
		if bt.IsZero() {
			bt = b.Started
		}
		switch {
		case at.After(bt):
			return -1
		case bt.After(at):
			return 1
		}
		return 0
	})
	return views
}

// fetchTaskUsage loads usage for the given child sessions, skipping ones
// already cached or in flight.
func (m *UI) fetchTaskUsage(childIDs []string) tea.Cmd {
	if m.com == nil || m.com.Workspace == nil || m.session == nil {
		return nil
	}
	if m.tasks.inFlight == nil {
		m.tasks.inFlight = make(map[string]bool)
	}
	var cmds []tea.Cmd
	for _, id := range childIDs {
		if id == "" || m.tasks.inFlight[id] {
			continue
		}
		if _, ok := m.childSessions[id]; ok {
			continue
		}
		if cmd := m.fetchChildSession(id); cmd != nil {
			m.tasks.inFlight[id] = true
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// taskSnapshot converts the index into the shared display type.
func (m *UI) taskSnapshot() []common.AgentTask {
	views := m.taskViews()
	tasks := make([]common.AgentTask, len(views))
	for i, view := range views {
		state := agent.SubagentStateForReport(view.State)
		switch {
		case view.Stopping:
			state = agent.SubagentStopping
		case view.Running:
			state = agent.SubagentRunning
		}
		tasks[i] = common.AgentTask{
			Label:          view.Label,
			RunID:          view.RunID,
			ChildSessionID: view.ChildSessionID,
			State:          state,
			Detail:         view.Detail,
			Task:           view.Task,
			Access:         view.Access,
			ToolCalls:      view.ToolCalls,
			Started:        view.Started,
			Finished:       view.Finished,
			Model:          view.Model,
			Reasoning:      view.Reasoning,
			ModelName:      view.ModelName,
			ProviderName:   view.ProviderName,
			ContextWindow:  view.ContextWindow,
			ContextUsed:    view.Usage.contextUsed(),
			EstimatedUsage: view.Usage.estimated,
			Compacted:      view.Usage.compacted,
			Cost:           view.Usage.cost,
			HasUsage:       view.HasUsage,
			Running:        view.Running,
			Acked:          view.Acked,
			Stopping:       view.Stopping,
		}
	}
	return tasks
}

// taskUsageIDs returns the dialog's visible and selected child sessions plus
// a short lookahead, so scrolling stays cheap.
func (m *UI) taskUsageIDs(d *dialog.Tasks) []string {
	ids := d.VisibleTaskIDs()
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	const lookahead = 3
	extra := 0
	for _, view := range m.taskViews() {
		if extra == lookahead {
			break
		}
		if view.ChildSessionID == "" || seen[view.ChildSessionID] {
			continue
		}
		seen[view.ChildSessionID] = true
		ids = append(ids, view.ChildSessionID)
		extra++
	}
	return ids
}

// syncTasksDialog refreshes an open Tasks dialog when the task revision
// moved, and returns nil without doing anything otherwise.
func (m *UI) syncTasksDialog() tea.Cmd {
	if m.dialog == nil {
		return nil
	}
	d, ok := m.dialog.Dialog(dialog.TasksID).(*dialog.Tasks)
	if !ok || m.tasks.synced == m.tasks.revision {
		return nil
	}
	changed := d.SetTasks(m.taskSnapshot(), time.Now())
	m.tasks.synced = m.tasks.revision
	if !changed {
		return nil
	}
	return m.fetchTaskUsage(m.taskUsageIDs(d))
}

// resetChildSessions drops every cached child usage and invalidates fetches
// started for the previous session.
func (m *UI) resetChildSessions() {
	m.childSessions = make(map[string]childUsage)
	m.childSessionEpochs = make(map[string]uint64)
	m.childSessionGeneration++
	m.tasks.reset()
}

// applyChildSessionEvent caches usage from a child session event. It ignores
// parent and title sessions and invalidates any fetch started before it.
func (m *UI) applyChildSessionEvent(msg pubsub.Event[session.Session]) {
	if m.session == nil || m.com == nil || m.com.Workspace == nil ||
		msg.Payload.ParentSessionID != m.session.ID {
		return
	}
	if _, _, ok := m.com.Workspace.ParseAgentToolSessionID(msg.Payload.ID); !ok {
		return
	}
	if m.childSessions == nil {
		m.childSessions = make(map[string]childUsage)
	}
	if m.childSessionEpochs == nil {
		m.childSessionEpochs = make(map[string]uint64)
	}
	m.childSessionEpochs[msg.Payload.ID]++
	delete(m.tasks.inFlight, msg.Payload.ID)
	if msg.Type == pubsub.DeletedEvent {
		delete(m.childSessions, msg.Payload.ID)
		m.tasks.bump()
		return
	}
	m.childSessions[msg.Payload.ID] = childUsageFrom(msg.Payload)
	m.tasks.bump()
}

// applyChildSessionUsage stores a fetched child session unless it raced a
// reload or a newer event.
func (m *UI) applyChildSessionUsage(msg childSessionUsageMsg) {
	delete(m.tasks.inFlight, msg.childID)
	if m.session == nil || msg.parentID != m.session.ID ||
		msg.generation != m.childSessionGeneration ||
		msg.epoch != m.childSessionEpochs[msg.childID] ||
		msg.err != nil {
		return
	}
	if m.childSessions == nil {
		m.childSessions = make(map[string]childUsage)
	}
	m.childSessions[msg.childID] = msg.usage
	m.tasks.bump()
}

// childSessionID returns the child session created for a dispatch item, or ""
// when the item has no usable IDs or the workspace is unavailable.
func (m *UI) childSessionID(item chat.DispatchItem) string {
	if m.com == nil || m.com.Workspace == nil || item == nil {
		return ""
	}
	messageID := item.MessageID()
	toolCallID := item.ToolCall().ID
	if messageID == "" || toolCallID == "" {
		return ""
	}
	return m.com.Workspace.CreateAgentToolSessionID(messageID, toolCallID)
}

// fetchChildSession reads one child session's usage off the update loop.
func (m *UI) fetchChildSession(childID string) tea.Cmd {
	if m.com == nil || m.com.Workspace == nil || m.session == nil || childID == "" {
		return nil
	}
	ws := m.com.Workspace
	parentID := m.session.ID
	generation := m.childSessionGeneration
	epoch := m.childSessionEpochs[childID]
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		sess, err := ws.GetSession(ctx, childID)
		if err != nil {
			return childSessionUsageMsg{
				parentID:   parentID,
				childID:    childID,
				generation: generation,
				epoch:      epoch,
				err:        err,
			}
		}
		return childSessionUsageMsg{
			parentID:   parentID,
			childID:    childID,
			generation: generation,
			epoch:      epoch,
			usage:      childUsageFrom(sess),
		}
	}
}

// refreshChildSessions fetches usage for the dispatches the sidebar can show,
// running first, capped so loading a long session stays cheap.
func (m *UI) refreshChildSessions() tea.Cmd {
	if m.com == nil || m.com.Workspace == nil || m.session == nil {
		return nil
	}
	seen := make(map[string]bool)
	var ids []string
	for _, view := range m.taskViews() {
		if view.ChildSessionID == "" || seen[view.ChildSessionID] {
			continue
		}
		seen[view.ChildSessionID] = true
		ids = append(ids, view.ChildSessionID)
		if len(ids) == maxChildSessionFetches {
			break
		}
	}
	cmds := make([]tea.Cmd, 0, len(ids))
	for _, childID := range ids {
		if cmd := m.fetchChildSession(childID); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// subAgentModelInfo resolves the display name, provider name, and context
// window for a run's provider/model string, falling back to the raw IDs.
func subAgentModelInfo(cfg *config.Config, runModel string) (modelName, providerName string, contextWindow int64) {
	ref := config.ResolveModelRef(cfg, runModel)
	return ref.ModelName, ref.ProviderName, ref.ContextWindow
}

// canToggleSubAgents reports whether the sidebar's Subagents widget is
// currently displayable, so the key binding and the Commands item share one
// rule.
func (m *UI) canToggleSubAgents() bool {
	return m.state == uiChat && !m.isCompact && m.hasSession() && len(m.subAgentStatuses()) > 0
}

// toggleSubAgentsCollapsed flips the sidebar widget and reports whether it
// applied.
func (m *UI) toggleSubAgentsCollapsed() bool {
	if !m.canToggleSubAgents() {
		return false
	}
	m.subAgentsCollapsed = !m.subAgentsCollapsed
	return true
}

// subAgentStatuses is the sidebar's view of the session's subagents: every
// task, minus one that finished more than [subAgentIdleRetention] ago.
// Nothing repaints on a timer once every subagent is done, so a row retires
// on the next render rather than exactly on the deadline.
func (m *UI) subAgentStatuses() []subAgentView {
	views := m.taskViews()
	statuses := views[:0]
	for _, view := range views {
		finished := view.Finished
		if !view.Running && finished.IsZero() {
			// A canceled dispatch has no report time; retire it from when
			// it started instead of leaving it in the panel forever.
			finished = view.Started
		}
		if !view.Running && !finished.IsZero() &&
			time.Since(finished) > subAgentIdleRetention {
			continue
		}
		statuses = append(statuses, view)
	}
	return statuses
}

// countRunning reports how many of the given subagents are still working.
func countRunning(statuses []subAgentView) int {
	var n int
	for _, s := range statuses {
		if s.Running {
			n++
		}
	}
	return n
}

// runningSubAgents counts the subagents still working.
func (m *UI) runningSubAgents() int {
	return countRunning(m.subAgentStatuses())
}

// subAgentRow renders one subagent's line: a spinner and elapsed time while
// it works; once finished, the icon's color alone says so. In the full
// sidebar a stacked model/usage block follows; compact mode keeps one line.
func (m *UI) subAgentRow(status subAgentView, width int, details bool) string {
	t := m.com.Styles
	now := time.Now()

	icon := t.Resource.WorkingIcon.Render(subAgentSpinner(now))
	state := ""
	switch {
	case status.Stopping:
		state = "stopping"
		if timing := agent.DispatchTiming(agent.SubagentStopping, status.Started, time.Time{}, now); timing != "" {
			state += " " + timing
		}
	case status.Running:
		state = agent.DispatchTiming(agent.SubagentRunning, status.Started, time.Time{}, now)
	default:
		icon = common.AgentStateIcon(t, agent.SubagentStateForReport(status.State))
	}
	var extra string
	if state != "" {
		extra = t.Resource.RowDescBase.Foreground(t.Resource.DefaultDescFg).Render(state)
	}

	// The label is the description so Status truncates it, not the state.
	first, label := agent.SubagentDisplayName(status.Label)
	title := t.Tool.AgentName.Render(first)
	if first == "" {
		title, label = t.Tool.AgentLabel.Render(label), ""
	}
	row := common.Status(t, common.StatusOpts{
		Icon:             icon,
		Title:            title,
		Description:      label,
		DescriptionColor: t.Resource.DefaultTitleFg,
		ExtraContent:     extra,
	}, width)
	if !details {
		return row
	}
	if block := common.SubAgentInfoBlock(t, common.SubAgentInfo{
		ModelName:      status.ModelName,
		ProviderName:   status.ProviderName,
		Reasoning:      status.Reasoning,
		ContextUsed:    status.Usage.contextUsed(),
		ContextWindow:  status.ContextWindow,
		Cost:           status.Usage.cost,
		EstimatedUsage: status.Usage.estimated,
		HasUsage:       status.HasUsage,
		Compacted:      status.Usage.compacted,
	}, width); block != "" {
		row += "\n" + block
	}
	return row
}

// subAgentsHeader renders the Subagents section title with the running and
// retained counts. The marker and counts survive narrow widths; only the
// label truncates. It returns empty when there is nothing to count.
func (m *UI) subAgentsHeader(marker string, active, total, width int) string {
	if total <= 0 || width <= 0 {
		return ""
	}
	t := m.com.Styles
	count := fmt.Sprintf("%d (%d)", active, total)
	label := "Subagents"
	// Room left for the label after the marker, spaces, and count.
	avail := width - lipgloss.Width(marker) - 1 - 1 - lipgloss.Width(count)
	if avail <= 0 {
		return common.Section(t, t.Resource.Heading.Render(marker+" "+count), width)
	}
	if lipgloss.Width(label) > avail {
		label = ansi.Truncate(label, avail, "…")
	}
	return common.Section(t, t.Resource.Heading.Render(marker+" "+label+" "+count), width)
}

// subAgentsInfo renders the dispatched subagent section. It renders empty
// when nothing has been dispatched, so it costs no sidebar space until it has
// something to say.
func (m *UI) subAgentsInfo(statuses []subAgentView, width, maxItems int, isSection bool) string {
	if len(statuses) == 0 || maxItems <= 0 {
		return ""
	}

	t := m.com.Styles
	title := t.Resource.Heading.Render("Subagents")
	if isSection {
		title = m.subAgentsHeader("▾", countRunning(statuses), len(statuses), width)
		if title == "" {
			return ""
		}
	}

	rows := make([]string, 0, len(statuses))
	for _, status := range statuses {
		rows = append(rows, m.subAgentRow(status, width, isSection))
	}
	rows = truncateRows(rows, maxItems, t.Resource.AdditionalText)

	return lipgloss.NewStyle().Width(width).Render(fmt.Sprintf(
		"%s\n\n%s", title, lipgloss.JoinVertical(lipgloss.Left, rows...),
	))
}

// subAgentsCollapsedInfo renders the collapsed Subagents header with the
// running and retained counts. It returns empty when there is nothing to show.
func (m *UI) subAgentsCollapsedInfo(statuses []subAgentView, width int) string {
	return m.subAgentsHeader("▸", countRunning(statuses), len(statuses), width)
}
