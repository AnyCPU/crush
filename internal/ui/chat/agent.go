package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/tree"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// -----------------------------------------------------------------------------
// Agent Tool
// -----------------------------------------------------------------------------

// NestedToolContainer is an interface for tool items that can contain nested tool calls.
type NestedToolContainer interface {
	NestedTools() []ToolMessageItem
	SetNestedTools(tools []ToolMessageItem)
	AddNestedTool(tool ToolMessageItem)
}

// dispatchInfo is the run bookkeeping a dispatched subagent shows. Both a
// dispatch and a blocking agent or agentic_fetch call that moved to the
// background carry it, so the transcript, sidebar, and Tasks dialog read the
// same state.
type dispatchInfo struct {
	Label     string
	RunID     string
	Task      string
	Access    string
	Model     string
	Reasoning string
	// State is the latest report's outcome. Running is separate and stays
	// authoritative while the run is live.
	State      message.SubAgentReportState
	Detail     string
	Started    time.Time
	ReportedAt time.Time
	reported   bool
	// stopRequestedAt is when the user asked to stop this run, zero when
	// they did not. Stopping is derived from it and stopTimeout.
	stopRequestedAt time.Time
	// resultModel and resultReasoning cache the model and effort the tool
	// result named, which is the original run when nothing newer is known.
	resultModel     string
	resultReasoning string
}

// DispatchItem is a tool item that drives a subagent run. The UI uses it
// generically so an agent_dispatch row and a backgrounded agentic_fetch row
// are handled the same way.
type DispatchItem interface {
	ToolMessageItem
	DispatchLabel() string
	DispatchStatus() (DispatchStatus, bool)
	SetRunInfo(model, reasoning string)
	MarkDispatchRunning(runID string)
	MarkDispatchReportedAt(report message.SubAgentReport, at time.Time)
	// MarkDispatchStopping records a stop request if the run is live and
	// its start has landed, and reports whether it took effect.
	MarkDispatchStopping() bool
	// UnmarkDispatchStopping clears a stop request, as when the cancel
	// call itself failed.
	UnmarkDispatchStopping()
}

// DispatchStatus describes what a dispatched subagent is up to.
type DispatchStatus struct {
	Label     string
	RunID     string
	State     message.SubAgentReportState
	Task      string
	Access    string
	ToolCalls int
	Detail    string
	Running   bool
	// Acked reports that the tool result landed without error, so the
	// backend dispatch exists. A row can look running before then: its
	// label comes from the streamed tool input.
	Acked bool
	// Stopping reports an accepted stop request still within its display
	// window. Running stays true until the report lands.
	Stopping  bool
	Started   time.Time
	Finished  time.Time // When its report landed; zero while running.
	Model     string
	Reasoning string
}

// stopTimeout bounds how long a requested stop is shown before the row
// reverts to running. Report delivery is best-effort and a cancel call cannot
// tell a no-match from a stop, so the display must not depend on a report
// that might never arrive.
const stopTimeout = 15 * time.Second

// startRun begins a run, clearing any previous report. An empty run ID
// leaves the current one alone, since a plain reopen keeps it.
func (d *dispatchInfo) startRun(runID string) {
	d.reported = false
	if runID != "" {
		d.RunID = runID
	}
	d.State = message.SubAgentReportFinished
	d.Detail = ""
	d.Started = time.Now()
	d.ReportedAt = time.Time{}
	d.stopRequestedAt = time.Time{}
}

// applyReport records an arriving report. State and run info are applied
// even for a report already seen, so a duplicate arriving with more detail
// still shows it.
func (d *dispatchInfo) applyReport(report message.SubAgentReport, at time.Time) {
	d.reported = true
	d.stopRequestedAt = time.Time{}
	d.State = report.ReportState()
	d.Detail = report.Detail
	if report.RunID != "" {
		d.RunID = report.RunID
	}
	if !at.IsZero() {
		d.ReportedAt = at
	}
	d.setRunInfo(report.Model, report.Reasoning)
}

// setRunInfo records the latest model and effort. Empty info is ignored: a
// plain reopen carries none, and clearing the dispatch's own model would be
// wrong.
func (d *dispatchInfo) setRunInfo(model, reasoning string) {
	if model == "" && reasoning == "" {
		return
	}
	d.Model, d.Reasoning = model, reasoning
}

// setResultInfo caches the model and effort the tool result named.
func (d *dispatchInfo) setResultInfo(model, reasoning string) {
	d.resultModel, d.resultReasoning = model, reasoning
}

// runInfo names the subagent's current model and effort. An explicit
// override wins over the tool result it was built from.
func (d *dispatchInfo) runInfo() (model, reasoning string) {
	if d.Model != "" || d.Reasoning != "" {
		return d.Model, d.Reasoning
	}
	return d.resultModel, d.resultReasoning
}

// settled reports whether the run is over: it reported back, or the tool
// call failed and nothing ever started.
func (d *dispatchInfo) settled(result *message.ToolResult) bool {
	return d.reported || (result != nil && result.IsError)
}

// acked reports whether the start was acknowledged: the tool result landed
// without error. A dispatch row exists as soon as its streamed input names a
// label, which can be before the backend registered the run, so only an
// acknowledged start is safe to stop.
func (d *dispatchInfo) acked(result *message.ToolResult) bool {
	return result != nil && !result.IsError
}

// stopping reports whether a stop was requested and is still within its
// display window.
func (d *dispatchInfo) stopping() bool {
	return !d.stopRequestedAt.IsZero() && time.Since(d.stopRequestedAt) < stopTimeout
}

// requestStop records a stop request for a live, acknowledged run. It
// reports whether the run is stoppable and does not extend an active window.
func (d *dispatchInfo) requestStop(result *message.ToolResult) bool {
	if d.settled(result) || !d.acked(result) {
		return false
	}
	if !d.stopping() {
		d.stopRequestedAt = time.Now()
	}
	return true
}

// startedAt is when the tool call first appeared, falling back to now for a
// call that predates the field.
func startedAt(tc message.ToolCall) time.Time {
	if tc.StartedAtMs > 0 {
		return time.UnixMilli(tc.StartedAtMs)
	}
	return time.Now()
}

// normalizeAccess makes an empty access read, matching the tools.
func normalizeAccess(access string) string {
	return common.AgentAccess(access)
}

// HasNestedTools reports whether calls of the named tool render as a
// [NestedToolContainer], showing the tool calls of the agent session they
// started. Loading a transcript uses it to know which nested sessions to
// read before the items are built.
func HasNestedTools(toolName string) bool {
	switch toolName {
	case agent.AgentToolName, agent.AgentDispatchToolName, tools.AgenticFetchToolName:
		return true
	}
	return false
}

// AgentToolMessageItem is a message item that represents an agent tool call.
type AgentToolMessageItem struct {
	*baseToolMessageItem

	dispatchInfo

	nestedTools []ToolMessageItem
}

var (
	_ ToolMessageItem     = (*AgentToolMessageItem)(nil)
	_ NestedToolContainer = (*AgentToolMessageItem)(nil)
)

// NewAgentToolMessageItem creates a new [AgentToolMessageItem].
func NewAgentToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) *AgentToolMessageItem {
	t := &AgentToolMessageItem{}
	t.baseToolMessageItem = newBaseToolMessageItem(sty, toolCall, result, &AgentToolRenderContext{agent: t}, canceled)
	t.parseDispatchCall(toolCall)
	t.adoptDispatchResult(result)
	// For the agent tool we keep spinning until the tool call is finished.
	// A dispatched subagent runs on past its tool result, so it spins
	// until its report arrives instead.
	t.spinningFunc = func(state SpinningState) bool {
		if t.Label != "" {
			return !t.settled(t.result) && !state.IsCanceled()
		}
		return !state.HasResult() && !state.IsCanceled()
	}
	return t
}

// parseDispatchCall reads the task and access out of the tool call, and the
// label for an agent_dispatch. The tool call arrives with its input still
// streaming, so it is re-read on every update until it parses rather than
// once at construction.
func (a *AgentToolMessageItem) parseDispatchCall(toolCall message.ToolCall) {
	switch toolCall.Name {
	case agent.AgentDispatchToolName:
		if a.Label != "" {
			return
		}
		var params agent.AgentDispatchParams
		if json.Unmarshal([]byte(toolCall.Input), &params) != nil {
			return
		}
		a.Label = strings.TrimSpace(params.Label)
		if a.Label == "" {
			return
		}
		a.Task = params.Prompt
		a.Access = normalizeAccess(params.Access)
		a.State = message.SubAgentReportFinished
		if a.Started.IsZero() {
			a.Started = startedAt(toolCall)
		}
	case agent.AgentToolName:
		// A blocking call becomes a dispatch only when it is moved to the
		// background; until then it still names the task it will show.
		var params agent.AgentParams
		if json.Unmarshal([]byte(toolCall.Input), &params) != nil {
			return
		}
		if a.Task == "" {
			a.Task = params.Prompt
		}
		a.Access = normalizeAccess(params.Access)
	}
}

// adoptDispatchResult takes the subagent name and run identity the result
// gave, which is the name the report arrives under. A blocking agent call
// that moved to the background becomes a dispatched subagent here.
func (a *AgentToolMessageItem) adoptDispatchResult(result *message.ToolResult) {
	if result == nil || result.Metadata == "" {
		return
	}
	var probe struct {
		Backgrounded bool `json:"backgrounded"`
	}
	if json.Unmarshal([]byte(result.Metadata), &probe) == nil && probe.Backgrounded {
		var meta agent.AgentBackgroundMetadata
		if json.Unmarshal([]byte(result.Metadata), &meta) != nil || meta.Label == "" {
			return
		}
		a.Label = meta.Label
		if meta.RunID != "" {
			a.RunID = meta.RunID
		}
		a.setResultInfo(meta.RunModel, meta.RunReasoning)
		if a.Task == "" {
			a.Task = meta.Task
		}
		if meta.Access != "" {
			a.Access = normalizeAccess(meta.Access)
		}
		if a.Started.IsZero() {
			a.Started = startedAt(a.ToolCall())
		}
		a.State = message.SubAgentReportFinished
		return
	}

	var meta agent.AgentDispatchResponseMetadata
	if json.Unmarshal([]byte(result.Metadata), &meta) != nil {
		return
	}
	if meta.Label != "" {
		a.Label = meta.Label
	}
	if meta.RunID != "" {
		a.RunID = meta.RunID
	}
	a.setResultInfo(meta.RunModel, meta.RunReasoning)
	if a.State == "" {
		a.State = message.SubAgentReportFinished
	}
}

// SetResult records the result and the subagent identity it carries.
func (a *AgentToolMessageItem) SetResult(res *message.ToolResult) {
	a.baseToolMessageItem.SetResult(res)
	a.adoptDispatchResult(res)
}

// SetToolCall updates the tool call, picking up the dispatch details once the
// streamed input is complete enough to parse.
func (a *AgentToolMessageItem) SetToolCall(tc message.ToolCall) {
	a.baseToolMessageItem.SetToolCall(tc)
	a.parseDispatchCall(tc)
}

// DispatchLabel returns the label of the subagent this item dispatched, or
// the empty string for a synchronous agent call.
func (a *AgentToolMessageItem) DispatchLabel() string { return a.Label }

// MarkDispatchRunning puts the item back into its working state after its
// subagent was reopened with a follow-up.
func (a *AgentToolMessageItem) MarkDispatchRunning(runID string) {
	wasStopping := !a.stopRequestedAt.IsZero()
	a.stopRequestedAt = time.Time{}
	if !a.reported {
		if wasStopping {
			a.clearCache()
			a.Bump()
		}
		return
	}
	a.startRun(runID)
	a.clearCache()
	a.Bump()
}

// MarkDispatchStopping records a stop request for a live, acknowledged run.
func (a *AgentToolMessageItem) MarkDispatchStopping() bool {
	if a.Status() == ToolStatusCanceled || !a.requestStop(a.result) {
		return false
	}
	a.clearCache()
	a.Bump()
	return true
}

// UnmarkDispatchStopping clears a stop request that did not reach the
// backend.
func (a *AgentToolMessageItem) UnmarkDispatchStopping() {
	if a.stopRequestedAt.IsZero() {
		return
	}
	a.stopRequestedAt = time.Time{}
	a.clearCache()
	a.Bump()
}

// SetRunInfo records the subagent's latest model and effort, from a follow-up
// that moved it or from its report.
func (a *AgentToolMessageItem) SetRunInfo(model, reasoning string) {
	a.setRunInfo(model, reasoning)
	a.clearCache()
	a.Bump()
}

// MarkDispatchReportedAt records that the dispatched subagent reported back,
// which stops the item's spinner and records its outcome.
func (a *AgentToolMessageItem) MarkDispatchReportedAt(report message.SubAgentReport, at time.Time) {
	a.applyReport(report, at)
	a.clearCache()
	a.Bump()
}

// MarkDispatchReported records a report that carries no timestamp, as when
// an item is settled from a state snapshot.
func (a *AgentToolMessageItem) MarkDispatchReported() {
	a.MarkDispatchReportedAt(message.SubAgentReport{}, time.Now())
}

// Advance implements [Animatable].
//
// Advances the parent's own spinner and every spinning nested tool in
// one frame, bumping the parent's F6 list-cache version. Nested tools
// are not list entries of their own — their IDs map to this parent's
// index in idInxMap and their renders are embedded inline in this
// parent's output — so the list only checks the parent's version.
// Without the bump, the list cache would serve the previously rendered
// frame indefinitely and the spinner would appear frozen.
func (a *AgentToolMessageItem) Advance() bool {
	if a.Status() == ToolStatusCanceled {
		return false
	}
	// A dispatched subagent keeps working after its tool result lands, so
	// its animation runs until the report arrives.
	if a.Label == "" && a.result != nil {
		return false
	}
	if a.Label != "" && a.settled(a.result) {
		return false
	}
	changed := a.anim.Advance()
	changed = advanceNested(a.nestedTools) || changed
	if changed {
		a.Bump()
	}
	return changed
}

// restyleAnim implements [animRestyler]. It also reaches nested tools,
// which are not list entries of their own and therefore never receive
// the call directly.
func (a *AgentToolMessageItem) restyleAnim() {
	a.baseToolMessageItem.restyleAnim()
	for _, nested := range a.nestedTools {
		if ar, ok := nested.(animRestyler); ok {
			ar.restyleAnim()
		}
	}
}

// advanceNested advances every spinning animatable tool in tools and
// reports whether any of them changed.
func advanceNested(tools []ToolMessageItem) bool {
	changed := false
	for _, nestedTool := range tools {
		if s, ok := nestedTool.(Animatable); ok && s.Spinning() && s.Advance() {
			changed = true
		}
	}
	return changed
}

// NestedTools returns the nested tools.
func (a *AgentToolMessageItem) NestedTools() []ToolMessageItem {
	return a.nestedTools
}

// SetNestedTools sets the nested tools.
//
// SetNestedTools always bumps the version. The previous design
// deduped when the slice's length and element pointers were
// unchanged, but the live update path in internal/ui/model/ui.go
// mutates existing children in place (SetToolCall / SetResult on the
// same pointers) and then calls SetNestedTools with the same slice.
// Pointer-equality dedupe in that case skips the parent Bump even
// though the parent's rendered output (which embeds the children
// inline) has changed, leaving a stale parent entry in the list
// cache. Always bumping is cheap (one uint64 increment) and called
// at most once per agent event; in the rare case the slice is
// truly unchanged the worst case is one extra parent re-render
// while every child cache hit stays warm.
func (a *AgentToolMessageItem) SetNestedTools(tools []ToolMessageItem) {
	a.nestedTools = tools
	a.clearCache()
	a.Bump()
}

// AddNestedTool adds a nested tool.
func (a *AgentToolMessageItem) AddNestedTool(tool ToolMessageItem) {
	// Mark nested tools as simple (compact) rendering.
	if s, ok := tool.(Compactable); ok {
		s.SetCompact(true)
	}
	a.nestedTools = append(a.nestedTools, tool)
	a.clearCache()
	a.Bump()
}

// DispatchStatus reports what a dispatched subagent is up to. The second
// return is false for a synchronous agent call or a refused dispatch.
func (a *AgentToolMessageItem) DispatchStatus() (DispatchStatus, bool) {
	if a.Label == "" || (a.result != nil && a.result.IsError) {
		return DispatchStatus{}, false
	}
	model, reasoning := a.runInfo()
	return DispatchStatus{
		Label:     a.Label,
		RunID:     a.RunID,
		State:     a.State,
		Task:      a.Task,
		Access:    a.Access,
		ToolCalls: len(a.nestedTools),
		Detail:    a.Detail,
		Running:   !a.settled(a.result) && a.Status() != ToolStatusCanceled,
		Acked:     a.acked(a.result),
		Stopping:  a.stopping(),
		Started:   a.Started,
		Finished:  a.ReportedAt,
		Model:     model,
		Reasoning: reasoning,
	}, true
}

// AgentToolRenderContext renders agent tool messages.
type AgentToolRenderContext struct {
	agent *AgentToolMessageItem
}

// RenderTool implements the [ToolRenderer] interface.
func (r *AgentToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	if !opts.ToolCall.Finished && !opts.IsCanceled() && len(r.agent.nestedTools) == 0 {
		return pendingTool(sty, prettifyToolName(opts.ToolCall.Name), opts.Anim, opts.Compact)
	}

	var params agent.AgentParams
	_ = json.Unmarshal([]byte(opts.ToolCall.Input), &params)

	prompt := params.Prompt
	if !opts.ExpandedContent {
		prompt = strings.ReplaceAll(prompt, "\n", " ")
	}

	// A dispatch is named for the subagent it launched, so its header
	// pairs with the report item that arrives later under the same label.
	var header string
	if r.agent.Label != "" {
		model, reasoning := r.agent.runInfo()
		header = subagentHeader(sty, subagentHeaderInfo{
			Status:    opts.Status,
			Name:      prettifyToolName(opts.ToolCall.Name),
			Label:     r.agent.Label,
			Model:     model,
			Reasoning: reasoning,
		}, cappedWidth, opts)
	} else {
		header = toolHeader(sty, opts.Status, "Agent", cappedWidth, opts)
	}
	if opts.Compact {
		return header
	}

	// Build the task tag and prompt.
	taskTag := sty.Tool.AgentTaskTag.Render("Task")
	taskTagWidth := lipgloss.Width(taskTag)

	// Calculate remaining width for prompt.
	remainingWidth := min(cappedWidth-taskTagWidth-3, maxTextWidth-taskTagWidth-3) // -3 for spacing

	promptText := sty.Tool.AgentPrompt.Width(remainingWidth).Render(prompt)

	header = lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		"",
		lipgloss.JoinHorizontal(
			lipgloss.Left,
			taskTag,
			" ",
			promptText,
		),
	)

	// Build tree with nested tool calls.
	childTools := tree.Root(header)

	addNestedTools(sty, childTools, r.agent.nestedTools, remainingWidth, opts.ExpandedContent)

	// Build parts.
	var parts []string
	parts = append(parts, roundedTree(childTools, taskTagWidth-5).String())

	// Show animation if still running. A dispatch has its result the
	// moment the subagent starts, so it animates until the report lands
	// instead.
	stillRunning := !opts.HasResult()
	if r.agent.Label != "" {
		stillRunning = !r.agent.settled(r.agent.result)
	}
	if stillRunning && !opts.IsCanceled() {
		parts = append(parts, "", opts.Anim.Render())
	}

	result := lipgloss.JoinVertical(lipgloss.Left, parts...)

	// Add body content when completed. A dispatch result only says the
	// subagent started, which is bookkeeping rather than output; its real
	// output arrives later as its own report item.
	if r.agent.Label != "" {
		return result
	}
	if opts.HasResult() && opts.Result.Content != "" {
		body := toolOutputMarkdownContent(sty, opts.Result.Content, cappedWidth-toolBodyLeftPaddingTotal, opts.ExpandedContent)
		return joinToolParts(result, body)
	}

	return result
}

// -----------------------------------------------------------------------------
// Agentic Fetch Tool
// -----------------------------------------------------------------------------

// AgenticFetchToolMessageItem is a message item that represents an agentic fetch tool call.
type AgenticFetchToolMessageItem struct {
	*baseToolMessageItem

	dispatchInfo

	nestedTools []ToolMessageItem
}

var (
	_ ToolMessageItem     = (*AgenticFetchToolMessageItem)(nil)
	_ NestedToolContainer = (*AgenticFetchToolMessageItem)(nil)
	_ DispatchItem        = (*AgenticFetchToolMessageItem)(nil)
)

// NewAgenticFetchToolMessageItem creates a new [AgenticFetchToolMessageItem].
func NewAgenticFetchToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) *AgenticFetchToolMessageItem {
	t := &AgenticFetchToolMessageItem{}
	t.baseToolMessageItem = newBaseToolMessageItem(sty, toolCall, result, &AgenticFetchToolRenderContext{fetch: t}, canceled)
	t.parseFetchCall(toolCall)
	t.adoptBackground(result)
	// A fetch keeps spinning until the tool call finishes, or, once it was
	// moved to the background, until its report arrives.
	t.spinningFunc = func(state SpinningState) bool {
		if t.Label != "" {
			return !t.settled(t.result) && !state.IsCanceled()
		}
		return !state.HasResult() && !state.IsCanceled()
	}
	return t
}

// parseFetchCall caches the task the row will show. The label only exists
// once the call is moved to the background.
func (a *AgenticFetchToolMessageItem) parseFetchCall(toolCall message.ToolCall) {
	if a.Label != "" {
		return
	}
	var params agenticFetchParams
	if json.Unmarshal([]byte(toolCall.Input), &params) != nil {
		return
	}
	if a.Task == "" {
		a.Task = params.Prompt
	}
	a.Access = "read"
}

// adoptBackground turns a backgrounded fetch into a dispatch row.
func (a *AgenticFetchToolMessageItem) adoptBackground(result *message.ToolResult) {
	if result == nil || result.Metadata == "" {
		return
	}
	var meta agent.AgentBackgroundMetadata
	if json.Unmarshal([]byte(result.Metadata), &meta) != nil || !meta.Backgrounded || meta.Label == "" {
		return
	}
	a.Label = meta.Label
	if meta.RunID != "" {
		a.RunID = meta.RunID
	}
	a.setResultInfo(meta.RunModel, meta.RunReasoning)
	if a.Task == "" {
		a.Task = meta.Task
	}
	a.Access = normalizeAccess(meta.Access)
	if a.Started.IsZero() {
		a.Started = startedAt(a.ToolCall())
	}
	a.State = message.SubAgentReportFinished
}

// SetResult records the result and adopts a background handoff.
func (a *AgenticFetchToolMessageItem) SetResult(res *message.ToolResult) {
	a.baseToolMessageItem.SetResult(res)
	a.adoptBackground(res)
}

// SetToolCall updates the tool call and re-reads the task while streaming.
func (a *AgenticFetchToolMessageItem) SetToolCall(tc message.ToolCall) {
	a.baseToolMessageItem.SetToolCall(tc)
	a.parseFetchCall(tc)
}

// DispatchLabel returns the label the fetch took when it was backgrounded.
func (a *AgenticFetchToolMessageItem) DispatchLabel() string { return a.Label }

// SetRunInfo records the subagent's latest model and effort.
func (a *AgenticFetchToolMessageItem) SetRunInfo(model, reasoning string) {
	a.setRunInfo(model, reasoning)
	a.clearCache()
	a.Bump()
}

// MarkDispatchRunning puts a reopened backgrounded fetch back to work.
func (a *AgenticFetchToolMessageItem) MarkDispatchRunning(runID string) {
	wasStopping := !a.stopRequestedAt.IsZero()
	a.stopRequestedAt = time.Time{}
	if !a.reported {
		if wasStopping {
			a.clearCache()
			a.Bump()
		}
		return
	}
	a.startRun(runID)
	a.clearCache()
	a.Bump()
}

// MarkDispatchStopping records a stop request for a live, acknowledged run.
func (a *AgenticFetchToolMessageItem) MarkDispatchStopping() bool {
	if a.Status() == ToolStatusCanceled || !a.requestStop(a.result) {
		return false
	}
	a.clearCache()
	a.Bump()
	return true
}

// UnmarkDispatchStopping clears a stop request that did not reach the
// backend.
func (a *AgenticFetchToolMessageItem) UnmarkDispatchStopping() {
	if a.stopRequestedAt.IsZero() {
		return
	}
	a.stopRequestedAt = time.Time{}
	a.clearCache()
	a.Bump()
}

// MarkDispatchReportedAt records the fetch's report.
func (a *AgenticFetchToolMessageItem) MarkDispatchReportedAt(report message.SubAgentReport, at time.Time) {
	a.applyReport(report, at)
	a.clearCache()
	a.Bump()
}

// MarkDispatchReported records a report that carries no timestamp.
func (a *AgenticFetchToolMessageItem) MarkDispatchReported() {
	a.MarkDispatchReportedAt(message.SubAgentReport{}, time.Now())
}

// DispatchStatus reports what a backgrounded fetch is up to. The second
// return is false while it is still a plain blocking call.
func (a *AgenticFetchToolMessageItem) DispatchStatus() (DispatchStatus, bool) {
	if a.Label == "" || (a.result != nil && a.result.IsError) {
		return DispatchStatus{}, false
	}
	model, reasoning := a.runInfo()
	return DispatchStatus{
		Label:     a.Label,
		RunID:     a.RunID,
		State:     a.State,
		Task:      a.Task,
		Access:    a.Access,
		ToolCalls: len(a.nestedTools),
		Detail:    a.Detail,
		Running:   !a.settled(a.result) && a.Status() != ToolStatusCanceled,
		Acked:     a.acked(a.result),
		Stopping:  a.stopping(),
		Started:   a.Started,
		Finished:  a.ReportedAt,
		Model:     model,
		Reasoning: reasoning,
	}, true
}

// Advance implements [Animatable]. See [AgentToolMessageItem.Advance]
// for the parent-bump rationale; without an override the embedded base
// Advance would never advance the nested children.
func (a *AgenticFetchToolMessageItem) Advance() bool {
	if a.Status() == ToolStatusCanceled {
		return false
	}
	if a.Label == "" && a.result != nil {
		return false
	}
	if a.Label != "" && a.settled(a.result) {
		return false
	}
	changed := a.anim.Advance()
	changed = advanceNested(a.nestedTools) || changed
	if changed {
		a.Bump()
	}
	return changed
}

// restyleAnim implements [animRestyler]. See
// [AgentToolMessageItem.restyleAnim] for the nested-tool rationale.
func (a *AgenticFetchToolMessageItem) restyleAnim() {
	a.baseToolMessageItem.restyleAnim()
	for _, nested := range a.nestedTools {
		if ar, ok := nested.(animRestyler); ok {
			ar.restyleAnim()
		}
	}
}

// NestedTools returns the nested tools.
func (a *AgenticFetchToolMessageItem) NestedTools() []ToolMessageItem {
	return a.nestedTools
}

// SetNestedTools sets the nested tools. Always bumps the version;
// see [AgentToolMessageItem.SetNestedTools] for the rationale.
func (a *AgenticFetchToolMessageItem) SetNestedTools(tools []ToolMessageItem) {
	a.nestedTools = tools
	a.clearCache()
	a.Bump()
}

// AddNestedTool adds a nested tool.
func (a *AgenticFetchToolMessageItem) AddNestedTool(tool ToolMessageItem) {
	// Mark nested tools as simple (compact) rendering.
	if s, ok := tool.(Compactable); ok {
		s.SetCompact(true)
	}
	a.nestedTools = append(a.nestedTools, tool)
	a.clearCache()
	a.Bump()
}

// AgenticFetchToolRenderContext renders agentic fetch tool messages.
type AgenticFetchToolRenderContext struct {
	fetch *AgenticFetchToolMessageItem
}

// agenticFetchParams matches tools.AgenticFetchParams.
type agenticFetchParams struct {
	URL    string `json:"url,omitempty"`
	Prompt string `json:"prompt"`
}

// RenderTool implements the [ToolRenderer] interface.
func (r *AgenticFetchToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	if !opts.ToolCall.Finished && !opts.IsCanceled() && len(r.fetch.nestedTools) == 0 {
		return pendingTool(sty, "Agentic Fetch", opts.Anim, opts.Compact)
	}

	var params agenticFetchParams
	_ = json.Unmarshal([]byte(opts.ToolCall.Input), &params)

	prompt := params.Prompt
	if !opts.ExpandedContent {
		prompt = strings.ReplaceAll(prompt, "\n", " ")
	}

	// Build header with optional URL param.
	var toolParams []string
	if params.URL != "" {
		toolParams = append(toolParams, params.URL)
	}

	if r.fetch.Label != "" {
		toolParams = []string{subagentTarget(sty, r.fetch.Label)}
	}
	header := toolHeader(sty, opts.Status, "Agentic Fetch", cappedWidth, opts, toolParams...)
	if opts.Compact {
		return header
	}

	// Build the prompt tag.
	promptTag := sty.Tool.AgenticFetchPromptTag.Render("Prompt")
	promptTagWidth := lipgloss.Width(promptTag)

	// Calculate remaining width for prompt text.
	remainingWidth := min(cappedWidth-promptTagWidth-3, maxTextWidth-promptTagWidth-3) // -3 for spacing

	promptText := sty.Tool.AgentPrompt.Width(remainingWidth).Render(prompt)

	header = lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		"",
		lipgloss.JoinHorizontal(
			lipgloss.Left,
			promptTag,
			" ",
			promptText,
		),
	)

	// Build tree with nested tool calls.
	childTools := tree.Root(header)

	addNestedTools(sty, childTools, r.fetch.nestedTools, remainingWidth, opts.ExpandedContent)

	// Build parts.
	var parts []string
	parts = append(parts, roundedTree(childTools, promptTagWidth-5).String())

	// Show animation if still running.
	if !opts.HasResult() && !opts.IsCanceled() {
		parts = append(parts, "", opts.Anim.Render())
	}

	result := lipgloss.JoinVertical(lipgloss.Left, parts...)

	// Add body content when completed.
	if opts.HasResult() && opts.Result.Content != "" {
		body := toolOutputMarkdownContent(sty, opts.Result.Content, cappedWidth-toolBodyLeftPaddingTotal, opts.ExpandedContent)
		return joinToolParts(result, body)
	}

	return result
}

// collapsedNestedTools is how many of a subagent's latest tool calls show
// while its item is collapsed. Drawing every call made a busy subagent's
// item slower on each frame and taller than the screen.
const collapsedNestedTools = 10

// addNestedTools adds a subagent's tool calls to its tree, only the latest
// ones unless the item is expanded.
func addNestedTools(sty *styles.Styles, root *tree.Tree, nested []ToolMessageItem, width int, expanded bool) {
	if hidden := len(nested) - collapsedNestedTools; hidden > 0 && !expanded {
		root.Child(sty.Tool.ParamMain.Render(fmt.Sprintf("… %d earlier tool calls", hidden)))
		nested = nested[hidden:]
	}
	for _, tool := range nested {
		root.Child(tool.Render(width))
	}
}

// subagentHeaderInfo is the run info a subagent header can show.
type subagentHeaderInfo struct {
	Status    ToolStatus
	Name      string
	Label     string
	Model     string
	Reasoning string
}

// subagentHeader renders "✓ Create Subagent → Betty date-impl (model=hyper/glm-5 · reasoning=high)", truncating the detail rather than dropping it.
func subagentHeader(sty *styles.Styles, info subagentHeaderInfo, width int, opts *ToolRenderOpts) string {
	header := toolHeader(sty, info.Status, info.Name, width, opts, subagentTarget(sty, info.Label))
	detail := ""
	if info.Model != "" {
		detail = "model=" + info.Model
	}
	if info.Reasoning != "" {
		if detail != "" {
			detail += " · "
		}
		detail += "reasoning=" + info.Reasoning
	}
	const minDetailWidth = 12
	room := width - lipgloss.Width(header) - 1
	if detail == "" || room < minDetailWidth {
		return header
	}
	return header + " " + sty.Tool.ParamMain.Render(ansi.Truncate("("+detail+")", room, "…)"))
}

// SubagentReportTitle renders "Subagent Report → Name label" as a report's
// header does, for places that show a report without its status icon.
func SubagentReportTitle(sty *styles.Styles, label string) string {
	return sty.Tool.NameNormal.Render("Subagent Report") + " " + subagentTarget(sty, label)
}

// subagentTarget renders "→ Name label", how every subagent header names one.
func subagentTarget(sty *styles.Styles, label string) string {
	return sty.Tool.MCPArrow.String() + " " + RenderSubagentName(sty, label)
}

// RenderSubagentName renders the accented first name apart from the label.
func RenderSubagentName(sty *styles.Styles, label string) string {
	return common.RenderAgentName(sty, label)
}

// runInfoFromResult reads the model and effort a subagent tool result
// recorded: a dispatch or send override, or a backgrounded blocking call.
func runInfoFromResult(result *message.ToolResult) (model, reasoning string) {
	if result == nil || result.Metadata == "" {
		return "", ""
	}
	var meta struct {
		RunModel     string `json:"run_model"`
		RunReasoning string `json:"run_reasoning"`
	}
	if json.Unmarshal([]byte(result.Metadata), &meta) != nil {
		return "", ""
	}
	return meta.RunModel, meta.RunReasoning
}
