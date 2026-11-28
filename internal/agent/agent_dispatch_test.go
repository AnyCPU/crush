package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func dispatchCall(t *testing.T, id, label, access string) message.ToolCall {
	t.Helper()
	input, err := json.Marshal(AgentDispatchParams{Prompt: "do " + label, Label: label, Access: access})
	require.NoError(t, err)
	return message.ToolCall{ID: id, Name: AgentDispatchToolName, Input: string(input), Finished: true}
}

func TestDispatchHistory(t *testing.T) {
	t.Parallel()

	dispatchMeta, err := json.Marshal(AgentDispatchResponseMetadata{
		Label:        "a",
		RunModel:     "mock/one",
		RunReasoning: "high",
	})
	require.NoError(t, err)
	reopenMeta, err := json.Marshal(AgentSendResponseMetadata{
		Label:        "a",
		Reopened:     true,
		RunModel:     "mock/two",
		RunReasoning: "low",
	})
	require.NoError(t, err)

	msgs := []message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{
			dispatchCall(t, "c1", "a", ""),
			dispatchCall(t, "c2", "b", "write"),
		}},
		{ID: "t1", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: AgentDispatchToolName, Content: "started", Metadata: string(dispatchMeta)},
			message.ToolResult{ToolCallID: "c2", Name: AgentDispatchToolName, Content: "started"},
		}},
		{ID: "u1", Role: message.User, Parts: []message.ContentPart{
			message.SubAgentReport{Label: "a", Output: "done", Model: "mock/one", Reasoning: "high"},
		}},
		// A refused dispatch under a running label changes nothing.
		{ID: "m2", Role: message.Assistant, Parts: []message.ContentPart{
			dispatchCall(t, "c3", "b", ""),
		}},
		{ID: "t2", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c3", Name: AgentDispatchToolName, Content: "already running", IsError: true},
		}},
		// A follow-up reopens a finished subagent.
		{ID: "t3", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c4", Name: AgentSendToolName, Metadata: string(reopenMeta)},
		}},
	}

	records := dispatchHistory(msgs)
	require.Equal(t, []string{"a", "b"}, records.order, "labels are recorded as names")

	a := records.byLabel["a"]
	require.Equal(t, "c1", a.CallID)
	require.Equal(t, accessRead, a.Access)
	require.True(t, a.Open, "a reopened subagent is open again")
	require.NotNil(t, a.LastReport)
	model, reasoning := a.runInfo()
	require.Equal(t, "mock/two", model, "an open dispatch uses the latest send's model")
	require.Equal(t, "low", reasoning, "an open dispatch ignores the stale report")
	require.Equal(t, "mock/one", a.LastReport.Model)

	b := records.byLabel["b"]
	require.Equal(t, "c2", b.CallID, "a refused dispatch must not replace the running one")
	require.Equal(t, "write", b.Access)
	require.True(t, b.Open)

	latest := LatestDispatches([]*message.Message{&msgs[0], &msgs[1], &msgs[2]})
	require.False(t, latest["a"].Open)
	require.True(t, latest["b"].Open)
	require.Equal(t, "mock/one", latest["a"].Model)
	require.Equal(t, "high", latest["a"].Reasoning)
}

func TestDispatchHistoryIgnoresStaleReportRunID(t *testing.T) {
	t.Parallel()

	dispatchMeta, err := json.Marshal(AgentDispatchResponseMetadata{Label: "a", RunID: "child#1"})
	require.NoError(t, err)
	reopenMeta, err := json.Marshal(AgentSendResponseMetadata{Label: "a", Reopened: true, RunID: "child#2"})
	require.NoError(t, err)

	msgs := []message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{
			dispatchCall(t, "c1", "a", ""),
		}},
		{ID: "t1", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: AgentDispatchToolName, Content: "started", Metadata: string(dispatchMeta)},
		}},
		{ID: "t2", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c2", Name: AgentSendToolName, Metadata: string(reopenMeta)},
		}},
		// A report from the first run lands after the reopen.
		{ID: "u1", Role: message.User, Parts: []message.ContentPart{
			message.SubAgentReport{Label: "a", Output: "late", RunID: "child#1", State: message.SubAgentReportFinished},
		}},
	}

	stale := dispatchHistory(msgs).byLabel["a"]
	require.True(t, stale.Open, "a stale report must not settle the new run")
	require.Nil(t, stale.LastReport)

	msgs = append(msgs, message.Message{ID: "u2", Role: message.User, Parts: []message.ContentPart{
		message.SubAgentReport{Label: "a", Output: "real", RunID: "child#2", State: message.SubAgentReportFinished},
	}})
	record := dispatchHistory(msgs).byLabel["a"]
	require.False(t, record.Open)
	require.Equal(t, "child#2", record.RunID)
	require.NotNil(t, record.LastReport)
	require.Equal(t, "real", record.LastReport.Output)
}

func TestDispatchHistoryRecordsReportState(t *testing.T) {
	t.Parallel()

	dispatchMeta, err := json.Marshal(AgentDispatchResponseMetadata{Label: "a", RunID: "child#1"})
	require.NoError(t, err)

	msgs := []message.Message{
		{ID: "m1", Role: message.Assistant, Parts: []message.ContentPart{
			dispatchCall(t, "c1", "a", ""),
		}},
		{ID: "t1", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: AgentDispatchToolName, Content: "started", Metadata: string(dispatchMeta)},
		}},
		{ID: "u1", Role: message.User, CreatedAt: 1234, Parts: []message.ContentPart{
			message.SubAgentReport{
				Label:  "a",
				Output: "Stopped: test done.",
				Failed: true,
				RunID:  "child#1",
				State:  message.SubAgentReportStopped,
				Detail: "test done",
			},
		}},
	}

	record := dispatchHistory(msgs).byLabel["a"]
	require.Equal(t, message.SubAgentReportStopped, record.State)
	require.Equal(t, "test done", record.Detail)
	require.EqualValues(t, 1234, record.ReportedAt)

	latest := LatestDispatches([]*message.Message{&msgs[0], &msgs[1], &msgs[2]})["a"]
	require.Equal(t, message.SubAgentReportStopped, latest.State)
	require.Equal(t, "test done", latest.Detail)
	require.EqualValues(t, 1234, latest.ReportedAt)
	require.Equal(t, "child#1", latest.RunID)
}

func TestDispatchedAgentRunIDPerGeneration(t *testing.T) {
	t.Parallel()

	entry := newDispatchedAgent("a", accessRead, "child", "parent", nil)
	_, first, ok := entry.claim()
	require.True(t, ok)
	require.Equal(t, fmt.Sprintf("child#%d", first), entry.runIDFor(first))

	entry.settle(first, runOutcome{resp: fantasy.NewTextResponse("done")})
	_, second, ok := entry.claim()
	require.True(t, ok)
	require.NotEqual(t, entry.runIDFor(first), entry.runIDFor(second),
		"each run gets a run ID of its own")
}

func TestSubagentStateForReport(t *testing.T) {
	t.Parallel()

	require.Equal(t, SubagentFailed, SubagentStateForReport(message.SubAgentReportFailed))
	require.Equal(t, SubagentStopped, SubagentStateForReport(message.SubAgentReportStopped))
	require.Equal(t, SubagentInterrupted, SubagentStateForReport(message.SubAgentReportInterrupted))
	require.Equal(t, SubagentFinished, SubagentStateForReport(message.SubAgentReportFinished))
	require.Equal(t, SubagentFinished, SubagentStateForReport(""))
}

func TestDispatchTiming(t *testing.T) {
	t.Parallel()

	started := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := started.Add(2 * time.Minute)

	require.Equal(t, "for 2m0s", DispatchTiming(SubagentRunning, started, time.Time{}, now))
	require.Equal(t, "for 2m0s", DispatchTiming(SubagentStopping, started, time.Time{}, now))
	require.Equal(t, "1m0s ago", DispatchTiming(SubagentFinished, started, now.Add(-time.Minute), now))
	require.Empty(t, DispatchTiming(SubagentFinished, started, time.Time{}, now))
	require.Empty(t, DispatchTiming(SubagentRunning, time.Time{}, time.Time{}, now))
}

func TestDispatchedAgentStaleRunCannotSettleNewerRun(t *testing.T) {
	t.Parallel()

	entry := newDispatchedAgent("a", accessRead, "child", "parent", nil)
	_, first, ok := entry.claim()
	require.True(t, ok)
	_, _, ok = entry.claim()
	require.False(t, ok, "a running subagent cannot be claimed twice")

	entry.settle(first, runOutcome{})
	_, second, ok := entry.claim()
	require.True(t, ok)

	// The first run's late cleanup must not end the second run.
	entry.settle(first, runOutcome{})
	require.True(t, entry.running())

	entry.settle(second, runOutcome{err: errors.New("failed")})
	require.Equal(t, dispatchFailed, entry.snapshot().State)
}

// newDispatchTestCoordinator returns a coordinator with just enough wiring to
// run detached subagents whose work is a stand-in function.
func newDispatchTestCoordinator(t *testing.T) (*coordinator, fakeEnv) {
	t.Helper()
	sa, env := newStreamTestAgent(t)
	return &coordinator{
		sessions:   env.sessions,
		messages:   env.messages,
		mainAgent:  sa,
		dispatched: csync.NewMap[string, *dispatchedAgent](),
	}, env
}

// startBlockingDispatch registers a running subagent whose run blocks until
// it is stopped.
func startBlockingDispatch(t *testing.T, c *coordinator, parentID, label string) *dispatchedAgent {
	t.Helper()
	entry := newDispatchedAgent(label, accessRead, "child-"+label, parentID, nil)
	ctx, gen, ok := entry.claim()
	require.True(t, ok)
	c.dispatched.Set(dispatchKey(parentID, label), entry)
	c.runDispatched(ctx, entry, gen, entry.runIDFor(gen), func(ctx context.Context) (fantasy.ToolResponse, error) {
		<-ctx.Done()
		return fantasy.NewTextErrorResponse("canceled"), nil
	})
	return entry
}

func TestCancelLeavesDispatchedSubAgentsRunning(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	parent, err := env.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)

	entry := startBlockingDispatch(t, c, parent.ID, "a")
	require.True(t, c.IsSessionBusy(entry.SessionID), "a running subagent's session is busy")

	c.Cancel(parent.ID)
	time.Sleep(100 * time.Millisecond)
	require.True(t, entry.running(), "interrupting the parent's turn must not stop its subagents")

	// Stopping it explicitly ends the run and records why, without a turn.
	require.True(t, entry.stop("not needed"))
	require.True(t, entry.awaitSettled(2*time.Second))
	require.False(t, c.IsSessionBusy(entry.SessionID))
	require.Equal(t, dispatchStopped, entry.snapshot().State)

	require.Eventually(t, func() bool {
		msgs, err := env.messages.List(t.Context(), parent.ID)
		if err != nil || len(msgs) != 1 {
			return false
		}
		reports := msgs[0].SubAgentReports()
		return len(reports) == 1 && reports[0].Failed && strings.Contains(reports[0].Output, "not needed")
	}, 2*time.Second, 20*time.Millisecond)
}

// Cancelling a subagent's own session is the stop path the UI uses: it ends
// the run and records a stopped report with the reason and run identity,
// without waking the parent.
func TestCancelOnSubAgentSessionStopsIt(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	parent, err := env.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)

	entry := startBlockingDispatch(t, c, parent.ID, "a")
	runID := entry.runIDFor(1)
	c.Cancel(entry.SessionID)
	require.True(t, entry.awaitSettled(2*time.Second))
	require.Equal(t, dispatchStopped, entry.snapshot().State)
	require.False(t, entry.stopping(), "a settled run is no longer stopping")

	require.Eventually(t, func() bool {
		msgs, err := env.messages.List(t.Context(), parent.ID)
		if err != nil || len(msgs) == 0 {
			return false
		}
		reports := msgs[len(msgs)-1].SubAgentReports()
		return len(reports) == 1 &&
			reports[0].State == message.SubAgentReportStopped &&
			reports[0].Detail == "cancelled by the user" &&
			reports[0].RunID == runID
	}, 2*time.Second, 20*time.Millisecond)
}

func TestCancelUnknownSessionLeavesSubAgentsRunning(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	parent, err := env.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)

	entry := startBlockingDispatch(t, c, parent.ID, "a")
	c.Cancel("no-such-session")
	time.Sleep(50 * time.Millisecond)
	require.True(t, entry.running(), "an unknown session must not stop anything")

	entry.stop("test cleanup")
	require.True(t, entry.awaitSettled(2*time.Second))
}

// While a stop is unwinding, agent_status says so; the live entry's state
// wins over its last report, including the old detail.
func TestSummarizeDispatchReportsStopping(t *testing.T) {
	t.Parallel()
	c, _ := newDispatchTestCoordinator(t)
	parentID := "parent"
	childID := c.sessions.CreateAgentToolSessionID("m1", "c1")

	entry := newDispatchedAgent("a", accessRead, childID, parentID, nil)
	ctx, gen, ok := entry.claim()
	require.True(t, ok)
	require.NotNil(t, ctx)
	require.True(t, entry.stop("cancelled by the user"))
	c.dispatched.Set(dispatchKey(parentID, "a"), entry)

	record := &dispatchRecord{
		Label:      "a",
		Access:     accessRead,
		MessageID:  "m1",
		CallID:     "c1",
		Open:       false,
		LastReport: &message.SubAgentReport{State: message.SubAgentReportFailed, Detail: "old failure"},
	}
	sum := c.summarizeDispatch(parentID, record, subAgentProgress{})
	require.Equal(t, SubagentStopping, sum.State)
	require.Empty(t, sum.Detail, "a live run must not inherit an old report's detail")
	require.Equal(t, "for 0s", sum.Timing)

	entry.settle(gen, runOutcome{})
}

func TestCancelAllStopsSubAgentsWithoutReporting(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	parent, err := env.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)

	a := startBlockingDispatch(t, c, parent.ID, "a")
	b := startBlockingDispatch(t, c, parent.ID, "b")

	c.CancelAll()
	require.False(t, a.running())
	require.False(t, b.running())

	time.Sleep(100 * time.Millisecond)
	msgs, err := env.messages.List(t.Context(), parent.ID)
	require.NoError(t, err)
	require.Empty(t, msgs, "shutdown must not write reports into a closing database")
}

func TestReconcileDispatchesReportsInterruptedOnce(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	ctx := t.Context()
	parent, err := env.sessions.Create(ctx, "parent")
	require.NoError(t, err)

	_, err = env.messages.Create(ctx, parent.ID, message.CreateMessageParams{
		Role: message.Assistant,
		Parts: []message.ContentPart{
			dispatchCall(t, "c1", "cut-off", ""),
			dispatchCall(t, "c2", "reported", ""),
		},
	})
	require.NoError(t, err)
	_, err = env.messages.Create(ctx, parent.ID, message.CreateMessageParams{
		Role: message.Tool,
		Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: AgentDispatchToolName, Content: "started"},
			message.ToolResult{ToolCallID: "c2", Name: AgentDispatchToolName, Content: "started"},
		},
	})
	require.NoError(t, err)
	_, err = env.messages.Create(ctx, parent.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.SubAgentReport{Label: "reported", Output: "all good"}},
	})
	require.NoError(t, err)

	c.reconcileDispatches(ctx, c.mainAgent, parent.ID)
	c.reconcileDispatches(ctx, c.mainAgent, parent.ID)

	msgs, err := env.messages.List(ctx, parent.ID)
	require.NoError(t, err)
	require.Len(t, msgs, 4, "exactly one interrupted report is written")
	reports := msgs[3].SubAgentReports()
	require.Len(t, reports, 1)
	require.Equal(t, "cut-off", reports[0].Label)
	require.True(t, reports[0].Failed)
	require.Equal(t, message.SubAgentReportInterrupted, reports[0].State)
	require.Equal(t, "Crush exited", reports[0].Detail)
	require.Contains(t, reports[0].Output, "Interrupted")

	// The parent's history now closes the dispatch.
	require.False(t, dispatchHistory(msgs).byLabel["cut-off"].Open)
}

func TestAgentStatusToolReportsLiveAndInterruptedSubAgents(t *testing.T) {
	t.Parallel()
	c, env := newDispatchTestCoordinator(t)
	ctx := t.Context()
	parent, err := env.sessions.Create(ctx, "parent")
	require.NoError(t, err)

	assistant, err := env.messages.Create(ctx, parent.ID, message.CreateMessageParams{
		Role: message.Assistant,
		Parts: []message.ContentPart{
			dispatchCall(t, "c1", "live", ""),
			dispatchCall(t, "c2", "dead", "write"),
		},
	})
	require.NoError(t, err)

	// The live one is running in this process and has made a tool call.
	childID := env.sessions.CreateAgentToolSessionID(assistant.ID, "c1")
	_, err = env.sessions.CreateTaskSession(ctx, childID, parent.ID, "Subagent: live")
	require.NoError(t, err)
	_, err = env.messages.Create(ctx, childID, message.CreateMessageParams{
		Role: message.Assistant,
		Parts: []message.ContentPart{
			message.TextContent{Text: "looking around"},
			message.ToolCall{ID: "x0", Name: "bash", Finished: true},
			message.ToolCall{ID: "x1", Name: "grep", Input: `{"pattern": "foo"}`, Finished: true},
		},
	})
	require.NoError(t, err)
	// A call the provider cut off before any input was written.
	_, err = env.messages.Create(ctx, childID, message.CreateMessageParams{
		Role:  message.Tool,
		Parts: []message.ContentPart{message.ToolResult{ToolCallID: "x0", Name: "bash", Content: "refused", IsError: true}},
	})
	require.NoError(t, err)
	entry := newDispatchedAgent("live", accessRead, childID, parent.ID, nil)
	_, _, ok := entry.claim()
	require.True(t, ok)
	c.dispatched.Set(dispatchKey(parent.ID, "live"), entry)

	tool := c.agentStatusTool()
	toolCtx := context.WithValue(ctx, tools.SessionIDContextKey, parent.ID)

	resp, err := tool.Run(toolCtx, fantasy.ToolCall{ID: "s1", Name: AgentStatusToolName, Input: `{}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "- live: running")
	require.Contains(t, resp.Content, `grep {"pattern":"foo"} [running]`)
	require.Contains(t, resp.Content, "- dead: interrupted")
	require.Contains(t, resp.Content, "write access")
	require.NotContains(t, resp.Content, "model=", "a nil runner reports no model")

	resp, err = tool.Run(toolCtx, fantasy.ToolCall{ID: "s2", Name: AgentStatusToolName, Input: `{"label":"live"}`})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "Task:\ndo live")
	require.Contains(t, resp.Content, "Latest output:\nlooking around")
	require.Contains(t, resp.Content, "\n- bash [error]\n")

	resp, err = tool.Run(toolCtx, fantasy.ToolCall{ID: "s3", Name: AgentStatusToolName, Input: `{"label":"nope"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
}

func TestAgentStatusToolReportsModelAndEffort(t *testing.T) {
	t.Parallel()
	c, env := newOverrideTestCoordinator(t)
	ctx := t.Context()
	parent, err := env.sessions.Create(ctx, "parent")
	require.NoError(t, err)

	assistant, err := env.messages.Create(ctx, parent.ID, message.CreateMessageParams{
		Role:  message.Assistant,
		Parts: []message.ContentPart{dispatchCall(t, "c1", "live", "")},
	})
	require.NoError(t, err)
	childID := env.sessions.CreateAgentToolSessionID(assistant.ID, "c1")
	_, err = env.sessions.CreateTaskSession(ctx, childID, parent.ID, "Subagent: live")
	require.NoError(t, err)
	child, err := env.sessions.Get(ctx, childID)
	require.NoError(t, err)
	child.PromptTokens, child.CompletionTokens, child.Cost = 100, 20, 0.12
	_, err = env.sessions.Save(ctx, child)
	require.NoError(t, err)

	model := c.mainModels().Large
	model.ModelCfg.ReasoningEffort = "high"
	entry := newDispatchedAgent("live", accessRead, childID, parent.ID, &mockSessionAgent{model: model})
	_, _, ok := entry.claim()
	require.True(t, ok)
	c.dispatched.Set(dispatchKey(parent.ID, "live"), entry)

	tool := c.agentStatusTool()
	toolCtx := context.WithValue(ctx, tools.SessionIDContextKey, parent.ID)
	resp, err := tool.Run(toolCtx, fantasy.ToolCall{ID: "s1", Name: AgentStatusToolName, Input: `{}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "model=mock/mock-reasoner")
	require.Contains(t, resp.Content, "reasoning=high")

	var meta AgentStatusResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Len(t, meta.Agents, 1)
	require.Equal(t, "mock/mock-reasoner", meta.Agents[0].Model)
	require.Equal(t, "high", meta.Agents[0].Reasoning)
	require.Equal(t, "Mock Reasoner", meta.Agents[0].ModelName)
	require.Equal(t, "Mock", meta.Agents[0].ProviderName)
	require.EqualValues(t, 8192, meta.Agents[0].ContextWindow)
	require.EqualValues(t, 120, meta.Agents[0].ContextUsed)
	require.True(t, meta.Agents[0].HasUsage)
	require.Equal(t, 0.12, meta.Agents[0].Cost)
}

// Finished subagents past the cap are forgotten, newest kept; running ones
// are never touched.
func TestPruneDispatchedKeepsRunningAndNewest(t *testing.T) {
	t.Parallel()
	c, _ := newDispatchTestCoordinator(t)
	base := time.Now()
	for i := range keptFinishedDispatches + 3 {
		entry := newDispatchedAgent(fmt.Sprintf("done-%02d", i), accessRead, "s", "p", nil)
		entry.ended = base.Add(time.Duration(i) * time.Second)
		c.dispatched.Set(dispatchKey("p", entry.Label), entry)
	}
	live := newDispatchedAgent("live", accessRead, "s", "p", nil)
	_, _, ok := live.claim()
	require.True(t, ok)
	c.dispatched.Set(dispatchKey("p", "live"), live)

	c.pruneDispatched()

	require.Equal(t, keptFinishedDispatches+1, c.dispatched.Len())
	_, ok = c.dispatched.Get(dispatchKey("p", "live"))
	require.True(t, ok, "a running subagent is never forgotten")
	_, ok = c.dispatched.Get(dispatchKey("p", "done-00"))
	require.False(t, ok, "the oldest finished subagent goes first")
	_, ok = c.dispatched.Get(dispatchKey("p", fmt.Sprintf("done-%02d", keptFinishedDispatches+2)))
	require.True(t, ok)
}

// A follow-up to a subagent pruned from the registry puts it back, so stop
// and status still reach it while it runs.
func TestReopenRestoresPrunedEntry(t *testing.T) {
	t.Parallel()
	c, env := newOverrideTestCoordinator(t)
	parent, err := env.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)
	release := make(chan struct{})
	agent := newMockAgent("mock", 4096, func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
		<-release
		return agentResultWithText("done"), nil
	})
	entry := newDispatchedAgent("betty-pruned", accessRead, "child", parent.ID, agent)

	runID, ok := c.reopen(entry, "more please", nil)
	require.True(t, ok)
	require.NotEmpty(t, runID, "a reopen names the run it started")
	got, ok := c.dispatched.Get(dispatchKey(parent.ID, "betty-pruned"))
	require.True(t, ok, "a reopened subagent is registered again")
	require.Same(t, entry, got)
	require.True(t, got.running())

	_, ok = c.reopen(entry, "again", nil)
	require.False(t, ok, "a second follow-up does not start a second run")
	// Stopped rather than finished, so no report turn starts on the parent.
	entry.stop("test done")
	close(release)
	require.True(t, entry.awaitSettled(5*time.Second))
}

// An old open dispatch with no run metadata still knows the model from its
// last report; that is better than showing nothing after a reopen.
func TestOpenDispatchRunInfoFallsBackToReport(t *testing.T) {
	t.Parallel()

	record := &dispatchRecord{
		Open:       true,
		LastReport: &message.SubAgentReport{Model: "mock/one", Reasoning: "high"},
	}
	model, reasoning := record.runInfo()
	require.Equal(t, "mock/one", model)
	require.Equal(t, "high", reasoning)

	record.RunModel, record.RunReasoning = "mock/two", "low"
	model, reasoning = record.runInfo()
	require.Equal(t, "mock/two", model)
	require.Equal(t, "low", reasoning)
}

// Subagents keep the title their dispatch gave them; generating another would
// add tokens and cost to their session and race the real usage update.
func TestSubAgentSkipsTitleGeneration(t *testing.T) {
	t.Parallel()

	a := &sessionAgent{isSubAgent: true}
	a.generateTitle(t.Context(), "session", "prompt")
}
