package agent

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
)

//go:embed templates/agent_status_tool.md
var agentStatusToolDescription string

const AgentStatusToolName = "agent_status"

type AgentStatusParams struct {
	Label string `json:"label,omitempty" description:"The name of one subagent, to show only its detail: its task, recent tool calls, and latest output. Omit to list every subagent in this session"`
}

// dispatchRecord is what a parent transcript says about one subagent label:
// the latest dispatch under it, and whether that dispatch is still waiting
// on a report.
type dispatchRecord struct {
	Label     string
	Access    string
	Task      string
	MessageID string
	CallID    string
	// Tool is the tool call that started this run: agent_dispatch, or the
	// agent or agentic_fetch tool when a blocking call was moved to the
	// background. It picks which agent a follow-up reopens into.
	Tool string
	// The model override as asked for; the result fills in the provider.
	Model     string
	Provider  string
	Reasoning string
	// RunModel and RunReasoning are the latest model and effective effort
	// in effect, for display. They survive a restart, unlike the runner.
	RunModel     string
	RunReasoning string
	// RunID names the latest run the transcript knows about. Empty on old
	// transcripts, where a report is matched by label alone.
	RunID string
	// Open is true while the latest dispatch or follow-up has no report.
	Open bool
	// State, Detail, and ReportedAt describe the latest report, for
	// display and replay.
	State      message.SubAgentReportState
	Detail     string
	ReportedAt int64
	LastReport *message.SubAgentReport
	prev       *dispatchRecord
}

// runInfo names the latest model and effective effort the transcript knows
// for this dispatch. Run metadata wins; a report is the fallback when an old
// transcript has none, whether or not the dispatch is open.
func (r *dispatchRecord) runInfo() (model, reasoning string) {
	if r.RunModel != "" || r.RunReasoning != "" {
		return r.RunModel, r.RunReasoning
	}
	if r.LastReport != nil {
		return r.LastReport.Model, r.LastReport.Reasoning
	}
	return "", ""
}

// dispatchRecords indexes a transcript's dispatches by label, keeping the
// order labels were first dispatched in.
type dispatchRecords struct {
	byLabel map[string]*dispatchRecord
	order   []string
}

// link files record as the latest under label.
func (r *dispatchRecords) link(record *dispatchRecord, label string) {
	record.Label = label
	record.prev = r.byLabel[label]
	if record.prev == nil {
		r.order = append(r.order, label)
	}
	r.byLabel[label] = record
}

// unlink takes record back out, so its label means what it did before.
func (r *dispatchRecords) unlink(record *dispatchRecord) {
	if r.byLabel[record.Label] != record {
		return
	}
	if record.prev != nil {
		r.byLabel[record.Label] = record.prev
		return
	}
	delete(r.byLabel, record.Label)
	r.order = slices.DeleteFunc(r.order, func(label string) bool { return label == record.Label })
}

// dispatchHistory replays a parent transcript in order to find, for each
// label, its latest dispatch and whether it has reported since. A label can
// be reused across a long session, and a finished subagent can be reopened
// by a follow-up, so only replaying the events in order gets this right.
func dispatchHistory(msgs []message.Message) dispatchRecords {
	records := dispatchRecords{byLabel: map[string]*dispatchRecord{}}
	byCallID := map[string]*dispatchRecord{}
	// bgCallMsg records the message a blocking subagent call lives in, so a
	// later "moved to background" result can derive its child session from
	// the same IDs the run used.
	bgCallMsg := map[string]string{}
	for _, msg := range msgs {
		for _, call := range msg.ToolCalls() {
			switch call.Name {
			case AgentToolName, tools.AgenticFetchToolName:
				bgCallMsg[call.ID] = msg.ID
				continue
			case AgentDispatchToolName:
			default:
				continue
			}
			var params AgentDispatchParams
			if json.Unmarshal([]byte(call.Input), &params) != nil {
				continue
			}
			label := strings.TrimSpace(params.Label)
			if label == "" {
				continue
			}
			record := &dispatchRecord{
				Label:     label,
				Access:    accessOrRead(params.Access),
				Task:      params.Prompt,
				MessageID: msg.ID,
				CallID:    call.ID,
				Tool:      AgentDispatchToolName,
				Model:     strings.TrimSpace(params.Model),
				Provider:  strings.TrimSpace(params.Provider),
				Reasoning: strings.TrimSpace(params.Reasoning),
				Open:      true,
			}
			// Filed under the label asked for until the result names it.
			records.link(record, label)
			byCallID[call.ID] = record
		}
		for _, result := range msg.ToolResults() {
			switch result.Name {
			case AgentDispatchToolName:
				record, ok := byCallID[result.ToolCallID]
				if !ok {
					continue
				}
				// A refused dispatch never started anything, so the label
				// still means whatever it meant before.
				if result.IsError {
					records.unlink(record)
					continue
				}
				// A started dispatch records the name it gave the subagent
				// and the model override it resolved, so a restart resumes
				// on the provider the dispatch actually used.
				var meta AgentDispatchResponseMetadata
				if result.Metadata != "" && json.Unmarshal([]byte(result.Metadata), &meta) == nil {
					record.Model = meta.Model
					record.Provider = meta.Provider
					record.Reasoning = meta.Reasoning
					record.RunModel = meta.RunModel
					record.RunReasoning = meta.RunReasoning
					if meta.RunID != "" {
						record.RunID = meta.RunID
					}
				}
				if name := strings.TrimSpace(meta.Label); name != "" && name != record.Label {
					records.unlink(record)
					records.link(record, name)
				}
			case AgentSendToolName:
				var meta AgentSendResponseMetadata
				if result.Metadata == "" || json.Unmarshal([]byte(result.Metadata), &meta) != nil || !meta.Reopened {
					continue
				}
				if record, ok := records.byLabel[meta.Label]; ok {
					record.Open = true
					record.State, record.Detail, record.ReportedAt = "", "", 0
					if meta.RunID != "" {
						record.RunID = meta.RunID
					}
					if meta.Model != "" || meta.Reasoning != "" {
						record.Model, record.Provider, record.Reasoning = meta.Model, meta.Provider, meta.Reasoning
					}
					if meta.RunModel != "" || meta.RunReasoning != "" {
						record.RunModel, record.RunReasoning = meta.RunModel, meta.RunReasoning
					}
				}
			case AgentToolName, tools.AgenticFetchToolName:
				// A blocking subagent that outran the threshold and was
				// moved to the background behaves from here on exactly
				// like a dispatch: its result carries the label it took,
				// and its report lands later under that label.
				var meta AgentBackgroundMetadata
				if result.Metadata == "" || json.Unmarshal([]byte(result.Metadata), &meta) != nil || !meta.Backgrounded {
					continue
				}
				label := strings.TrimSpace(meta.Label)
				if label == "" {
					continue
				}
				records.link(&dispatchRecord{
					Access:       accessOrRead(meta.Access),
					Task:         meta.Task,
					MessageID:    bgCallMsg[result.ToolCallID],
					CallID:       result.ToolCallID,
					Tool:         result.Name,
					RunID:        meta.RunID,
					RunModel:     meta.RunModel,
					RunReasoning: meta.RunReasoning,
					Open:         true,
				}, label)
			}
		}
		for _, report := range msg.SubAgentReports() {
			record, ok := records.byLabel[report.Label]
			if !ok {
				continue
			}
			// A report from an earlier run can land after a newer dispatch
			// or reopen; it must not settle that run.
			if report.RunID != "" && record.RunID != "" && report.RunID != record.RunID {
				continue
			}
			record.Open = false
			record.LastReport = &report
			record.State = report.ReportState()
			record.Detail = report.Detail
			record.ReportedAt = msg.CreatedAt
			if report.RunID != "" {
				record.RunID = report.RunID
			}
		}
	}
	return records
}

// reconcileDispatches tells a parent session about subagents that were cut
// off when Crush last exited. The transcript shows them dispatched and never
// reporting, and nothing in this process is running them, so without this the
// parent would wait forever on a report that is never coming.
//
// It runs once per session per process, only while the session is idle, so
// the report lands between turns rather than in the middle of one.
func (c *coordinator) reconcileDispatches(ctx context.Context, agent SessionAgent, sessionID string) {
	if _, done := c.reconciled.Load(sessionID); done || agent.HasActiveTurn(sessionID) {
		return
	}
	msgs, err := c.messages.List(ctx, sessionID)
	if err != nil {
		return
	}
	c.reconciled.Store(sessionID, struct{}{})

	records := dispatchHistory(msgs)
	for _, label := range records.order {
		record, ok := records.byLabel[label]
		if !ok || !record.Open {
			continue
		}
		if _, live := c.dispatched.Get(dispatchKey(sessionID, label)); live {
			continue
		}
		runModel, runReasoning := record.runInfo()
		c.recordDispatchReport(sessionID, message.SubAgentReport{
			Label:     label,
			Output:    "Interrupted: Crush exited while this subagent was running. Its session is kept; agent_send resumes it with its work in context.",
			Failed:    true,
			RunID:     record.RunID,
			State:     message.SubAgentReportInterrupted,
			Detail:    "Crush exited",
			Model:     runModel,
			Reasoning: runReasoning,
		})
	}
}

// agentStatusTool lets the main agent see what its subagents are doing.
func (c *coordinator) agentStatusTool() fantasy.AgentTool {
	return fantasy.NewParallelAgentTool(
		AgentStatusToolName,
		agentStatusToolDescription,
		func(ctx context.Context, params AgentStatusParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			parentSessionID := tools.GetSessionFromContext(ctx)
			if parentSessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session id missing from context")
			}
			msgs, err := c.messages.List(ctx, parentSessionID)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("read session: %w", err)
			}
			records := dispatchHistory(msgs)

			if label := strings.TrimSpace(params.Label); label != "" {
				record, ok := records.byLabel[label]
				if !ok {
					return fantasy.NewTextErrorResponse(fmt.Sprintf(
						"no subagent %q; known: %s",
						label, knownLabels(records),
					)), nil
				}
				text, sum := c.describeDispatch(ctx, parentSessionID, record, true)
				if sum.State == SubagentRunning || sum.State == SubagentStopping {
					text += "\n\n" + stillRunningNote
				}
				return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text),
					AgentStatusResponseMetadata{Agents: []AgentStatusSummary{sum}}), nil
			}

			if len(records.order) == 0 {
				return fantasy.NewTextResponse("No subagents dispatched."), nil
			}
			var (
				lines   []string
				meta    AgentStatusResponseMetadata
				running bool
			)
			for _, label := range records.order {
				record, ok := records.byLabel[label]
				if !ok {
					continue
				}
				text, sum := c.describeDispatch(ctx, parentSessionID, record, false)
				lines = append(lines, text)
				meta.Agents = append(meta.Agents, sum)
				running = running || sum.State == SubagentRunning || sum.State == SubagentStopping
			}
			if running {
				lines = append(lines, "", stillRunningNote)
			}
			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(strings.Join(lines, "\n")), meta), nil
		},
	)
}

// stillRunningNote ends a status result that shows a subagent still at work.
// A model that has run out of other work reaches for agent_status as a way
// to wait, and calls it again on every answer that says "running".
const stillRunningNote = "Running subagents report on their own and wake you when they do. " +
	"If nothing else needs doing, end your turn now rather than checking again."

func knownLabels(records dispatchRecords) string {
	var labels []string
	for _, label := range records.order {
		if _, ok := records.byLabel[label]; ok {
			labels = append(labels, label)
		}
	}
	if len(labels) == 0 {
		return "none"
	}
	return strings.Join(labels, ", ")
}

// AgentStatusResponseMetadata lets the UI draw agent_status results as rows.
type AgentStatusResponseMetadata struct {
	Agents []AgentStatusSummary `json:"agents"`
}

// AgentStatusSummary is one subagent's state, as agent_status reports it.
type AgentStatusSummary struct {
	Label     string        `json:"label"`
	State     SubagentState `json:"state"`
	Detail    string        `json:"detail,omitempty"` // Stop reason.
	Timing    string        `json:"timing,omitempty"` // "for 2m" or "5m ago".
	Access    string        `json:"access"`
	ToolCalls int           `json:"tool_calls"`
	Cost      float64       `json:"cost,omitempty"`
	// Model is provider/model. Reasoning is the effort in effect; both
	// are display only and empty when unknown.
	Model     string `json:"model,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	// Display snapshot resolved when the status was taken. HasUsage
	// separates a missing child session from a real zero.
	ModelName      string `json:"model_name,omitempty"`
	ProviderName   string `json:"provider_name,omitempty"`
	ContextWindow  int64  `json:"context_window,omitempty"`
	ContextUsed    int64  `json:"context_used,omitempty"`
	EstimatedUsage bool   `json:"estimated_usage,omitempty"`
	HasUsage       bool   `json:"has_usage,omitempty"`
	Compacted      bool   `json:"compacted,omitempty"`
}

// summarizeDispatch reads one subagent's state. The registry is the
// authority on a subagent this process is running; the transcript covers
// the rest, including those cut off by a restart.
func (c *coordinator) summarizeDispatch(parentSessionID string, record *dispatchRecord, activity subAgentProgress) AgentStatusSummary {
	sum := AgentStatusSummary{
		Label:          record.Label,
		State:          SubagentFinished,
		Access:         record.Access,
		ToolCalls:      activity.toolCalls,
		Cost:           activity.cost,
		ContextUsed:    activity.contextUsed,
		EstimatedUsage: activity.estimated,
		HasUsage:       activity.hasUsage,
		Compacted:      activity.compacted,
	}
	if record.LastReport != nil && !record.Open {
		sum.State = SubagentStateForReport(record.LastReport.ReportState())
		sum.Detail = record.LastReport.Detail
	}
	childID := c.sessions.CreateAgentToolSessionID(record.MessageID, record.CallID)
	entry, ok := c.dispatched.Get(dispatchKey(parentSessionID, record.Label))
	if !ok || entry.SessionID != childID {
		if record.Open {
			sum.State, sum.Detail = SubagentInterrupted, "Crush exited"
		}
		sum.Model, sum.Reasoning = record.runInfo()
		c.applyStatusModel(&sum, nil)
		return sum
	}
	var live *Model
	if runner := entry.runner(); runner != nil {
		m := runner.Model()
		live = &m
	}
	if model, reasoning := entry.runInfo(); model != "" || reasoning != "" {
		sum.Model, sum.Reasoning = model, reasoning
	} else {
		sum.Model, sum.Reasoning = record.runInfo()
	}
	c.applyStatusModel(&sum, live)
	snap := entry.snapshot()
	sum.State = snap.State.reported()
	if entry.stopping() {
		sum.State = SubagentStopping
	}
	// The live entry's state is authoritative: a previous run's detail is
	// stale here and only a stopped run has a reason to show.
	sum.Detail = ""
	sum.Timing = DispatchTiming(sum.State, snap.Started, snap.Ended, time.Now())
	if snap.State == dispatchStopped {
		sum.Detail = snap.StopReason
	}
	return sum
}

// applyStatusModel fills the display snapshot, preferring config so the
// status row and the sidebar agree, and falling back to the runner's model
// when config cannot resolve it.
func (c *coordinator) applyStatusModel(sum *AgentStatusSummary, live *Model) {
	var cfg *config.Config
	if c.cfg != nil {
		cfg = c.cfg.Config()
	}
	ref := config.ResolveModelRef(cfg, sum.Model)
	if live != nil && live.ModelCfg.Model != "" {
		if ref.ModelName == "" || ref.ModelName == ref.ModelID {
			ref.ModelName = cmp.Or(live.CatwalkCfg.Name, live.ModelCfg.Model)
		}
		if !ref.Resolved {
			if ref.ProviderName == "" || ref.ProviderName == ref.ProviderID {
				ref.ProviderName = cmp.Or(live.ProviderName, live.ModelCfg.Provider)
			}
			ref.ContextWindow = live.CatwalkCfg.ContextWindow
		}
	}
	sum.ModelName = ref.ModelName
	sum.ProviderName = ref.ProviderName
	sum.ContextWindow = ref.ContextWindow
}

// describeDispatch renders one subagent's status for the model.
func (c *coordinator) describeDispatch(ctx context.Context, parentSessionID string, record *dispatchRecord, detail bool) (string, AgentStatusSummary) {
	activity := c.subAgentActivity(ctx, c.sessions.CreateAgentToolSessionID(record.MessageID, record.CallID))
	sum := c.summarizeDispatch(parentSessionID, record, activity)

	var sb strings.Builder
	fmt.Fprintf(&sb, "- %s: %s", sum.Label, sum.State)
	if sum.Detail != "" {
		fmt.Fprintf(&sb, " (%s)", sum.Detail)
	}
	if sum.Timing != "" {
		fmt.Fprintf(&sb, " %s", sum.Timing)
	}
	fmt.Fprintf(&sb, ", %s access, %d tool calls", sum.Access, sum.ToolCalls)
	if sum.Model != "" {
		fmt.Fprintf(&sb, ", model=%s", sum.Model)
		if sum.Reasoning != "" {
			fmt.Fprintf(&sb, ", reasoning=%s", sum.Reasoning)
		}
	}
	if sum.Cost > 0 {
		fmt.Fprintf(&sb, ", $%.2f", sum.Cost)
	}
	if activity.lastCall != "" {
		fmt.Fprintf(&sb, "\n  latest: %s", activity.lastCall)
	}
	if !detail {
		return sb.String(), sum
	}

	fmt.Fprintf(&sb, "\n\nTask:\n%s", truncateForStatus(record.Task, 1500))
	if len(activity.recentCalls) > 0 {
		sb.WriteString("\n\nRecent tool calls, oldest first:")
		for _, line := range activity.recentCalls {
			fmt.Fprintf(&sb, "\n- %s", line)
		}
	}
	if activity.lastText != "" {
		fmt.Fprintf(&sb, "\n\nLatest output:\n%s", truncateForStatus(activity.lastText, 2000))
	}
	if record.LastReport != nil {
		fmt.Fprintf(&sb, "\n\nLast report:\n%s", truncateForStatus(record.LastReport.Output, 2000))
	}
	return sb.String(), sum
}

// subAgentProgress summarizes what a subagent session has done so far.
type subAgentProgress struct {
	toolCalls   int
	lastCall    string
	recentCalls []string
	lastText    string
	cost        float64
	contextUsed int64
	estimated   bool
	hasUsage    bool
	compacted   bool
}

func (c *coordinator) subAgentActivity(ctx context.Context, sessionID string) subAgentProgress {
	var progress subAgentProgress
	if session, err := c.sessions.Get(ctx, sessionID); err == nil {
		progress.cost = session.Cost
		progress.contextUsed = session.PromptTokens + session.CompletionTokens
		progress.estimated = session.EstimatedUsage
		progress.hasUsage = true
		progress.compacted = session.SummaryMessageID != ""
	}
	msgs, err := c.messages.List(ctx, sessionID)
	if err != nil {
		return progress
	}

	results := map[string]message.ToolResult{}
	for _, msg := range msgs {
		for _, result := range msg.ToolResults() {
			results[result.ToolCallID] = result
		}
	}

	const recent = 8
	var calls []message.ToolCall
	for _, msg := range msgs {
		if msg.Role != message.Assistant {
			continue
		}
		if text := strings.TrimSpace(msg.Content().Text); text != "" {
			progress.lastText = text
		}
		calls = append(calls, msg.ToolCalls()...)
	}
	progress.toolCalls = len(calls)
	// Only the calls shown are formatted; formatting every call made each
	// status check cost as much as the subagent's whole history.
	for _, call := range calls[max(0, len(calls)-recent):] {
		outcome := "running"
		if result, ok := results[call.ID]; ok {
			outcome = "ok"
			if result.IsError {
				outcome = "error"
			}
		}
		line := call.Name
		if input := truncateForStatus(compactJSON(call.Input), 120); input != "" {
			line += " " + input
		}
		progress.recentCalls = append(progress.recentCalls, fmt.Sprintf("%s [%s]", line, outcome))
	}
	if n := len(progress.recentCalls); n > 0 {
		progress.lastCall = progress.recentCalls[n-1]
	}
	return progress
}

// compactJSON squeezes tool input onto one line.
func compactJSON(input string) string {
	var v any
	if json.Unmarshal([]byte(input), &v) == nil {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return strings.Join(strings.Fields(input), " ")
}

func truncateForStatus(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return strings.TrimSpace(s[:limit]) + "..."
}

func formatElapsed(d time.Duration) string {
	return d.Round(time.Second).String()
}

// DispatchState is where the latest dispatch under a label stands, as far as
// a parent transcript can tell.
type DispatchState struct {
	// CallID is the agent_dispatch tool call that started it.
	CallID string
	// RunID names the latest run the transcript knows about.
	RunID string
	// Open is true while it has not reported since it was dispatched or
	// last reopened. An open dispatch is either still running or was cut
	// off; only the backend can say which.
	Open bool
	// State, Detail, and ReportedAt describe the latest report.
	State      message.SubAgentReportState
	Detail     string
	ReportedAt int64
	// Model and Reasoning are the latest run info known from the
	// transcript, for replay after a reload.
	Model     string
	Reasoning string
}

// LatestDispatches returns, for each subagent label in a parent transcript,
// the state of its latest dispatch.
func LatestDispatches(msgs []*message.Message) map[string]DispatchState {
	plain := make([]message.Message, 0, len(msgs))
	for _, msg := range msgs {
		if msg != nil {
			plain = append(plain, *msg)
		}
	}
	records := dispatchHistory(plain)
	states := make(map[string]DispatchState, len(records.byLabel))
	for label, record := range records.byLabel {
		model, reasoning := record.runInfo()
		states[label] = DispatchState{
			CallID:     record.CallID,
			RunID:      record.RunID,
			Open:       record.Open,
			State:      record.State,
			Detail:     record.Detail,
			ReportedAt: record.ReportedAt,
			Model:      model,
			Reasoning:  reasoning,
		}
	}
	return states
}
