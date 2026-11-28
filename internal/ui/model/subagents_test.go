package model

import (
	"context"
	"testing"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

// childSessionTestWorkspace serves the few workspace methods subagent usage
// tracking needs.
type childSessionTestWorkspace struct {
	workspace.Workspace

	cfg      *config.Config
	sessions map[string]session.Session
}

func (w *childSessionTestWorkspace) Config() *config.Config { return w.cfg }

func (w *childSessionTestWorkspace) CreateAgentToolSessionID(messageID, toolCallID string) string {
	return messageID + "$$" + toolCallID
}

func (w *childSessionTestWorkspace) ParseAgentToolSessionID(id string) (string, string, bool) {
	for i := range id {
		if i+1 < len(id) && id[i] == '$' && id[i+1] == '$' {
			return id[:i], id[i+2:], true
		}
	}
	return "", "", false
}

func (w *childSessionTestWorkspace) GetSession(_ context.Context, id string) (session.Session, error) {
	sess, ok := w.sessions[id]
	if !ok {
		return session.Session{}, context.Canceled
	}
	return sess, nil
}

func testSubAgentConfig() *config.Config {
	providers := csync.NewMap[string, config.ProviderConfig]()
	providers.Set("mock", config.ProviderConfig{
		ID:   "mock",
		Name: "Mock",
		Models: []catwalk.Model{
			{ID: "reasoner", Name: "Mock Reasoner", ContextWindow: 200_000},
		},
	})
	providers.Set("openrouter", config.ProviderConfig{ID: "openrouter", Name: "OpenRouter"})
	providers.Set("my/proxy", config.ProviderConfig{
		ID:   "my/proxy",
		Name: "Proxy",
		Models: []catwalk.Model{
			{ID: "model", Name: "Proxy Model", ContextWindow: 1_000},
		},
	})
	return &config.Config{Providers: providers}
}

func TestSubAgentModelInfo(t *testing.T) {
	t.Parallel()

	cfg := testSubAgentConfig()
	tests := []struct {
		name         string
		runModel     string
		wantModel    string
		wantProvider string
		wantWindow   int64
	}{
		{
			name:         "resolved model",
			runModel:     "mock/reasoner",
			wantModel:    "Mock Reasoner",
			wantProvider: "Mock",
			wantWindow:   200_000,
		},
		{
			name:         "unknown model falls back to ID",
			runModel:     "mock/missing",
			wantModel:    "missing",
			wantProvider: "Mock",
		},
		{
			name:         "unknown provider falls back to ID",
			runModel:     "ghost/reasoner",
			wantModel:    "reasoner",
			wantProvider: "ghost",
		},
		{
			name:      "bare model",
			runModel:  "just-model",
			wantModel: "just-model",
		},
		{
			name: "empty",
		},
		{
			name:         "provider with slash",
			runModel:     "my/proxy/model",
			wantModel:    "Proxy Model",
			wantProvider: "Proxy",
			wantWindow:   1_000,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			model, provider, window := subAgentModelInfo(cfg, tt.runModel)
			require.Equal(t, tt.wantModel, model)
			require.Equal(t, tt.wantProvider, provider)
			require.Equal(t, tt.wantWindow, window)
		})
	}
}

func TestApplyChildSessionEvent(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &childSessionTestWorkspace{cfg: testSubAgentConfig()}
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()

	u.applyChildSessionEvent(pubsub.Event[session.Session]{
		Type: pubsub.CreatedEvent,
		Payload: session.Session{
			ID:               "m1$$c1",
			ParentSessionID:  "parent",
			PromptTokens:     100,
			CompletionTokens: 20,
			Cost:             0.5,
		},
	})
	require.Equal(t, childUsage{
		promptTokens:     100,
		completionTokens: 20,
		cost:             0.5,
	}, u.childSessions["m1$$c1"])

	u.applyChildSessionEvent(pubsub.Event[session.Session]{
		Type:    pubsub.CreatedEvent,
		Payload: session.Session{ID: "m2$$c2", ParentSessionID: "other"},
	})
	require.NotContains(t, u.childSessions, "m2$$c2")

	u.applyChildSessionEvent(pubsub.Event[session.Session]{
		Type:    pubsub.CreatedEvent,
		Payload: session.Session{ID: "title-parent", ParentSessionID: "parent"},
	})
	require.NotContains(t, u.childSessions, "title-parent")

	u.applyChildSessionEvent(pubsub.Event[session.Session]{
		Type:    pubsub.DeletedEvent,
		Payload: session.Session{ID: "m1$$c1", ParentSessionID: "parent"},
	})
	require.NotContains(t, u.childSessions, "m1$$c1")
}

func TestApplyChildSessionUsageGuards(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()
	generation := u.childSessionGeneration
	u.childSessionEpochs["m1$$c1"] = 2
	usage := childUsage{promptTokens: 100, completionTokens: 20, cost: 0.5}

	u.applyChildSessionUsage(childSessionUsageMsg{
		parentID: "parent", childID: "m1$$c1",
		generation: generation, epoch: 1, usage: usage,
	})
	require.NotContains(t, u.childSessions, "m1$$c1", "a stale epoch is discarded")

	u.applyChildSessionUsage(childSessionUsageMsg{
		parentID: "parent", childID: "m1$$c1",
		generation: generation, epoch: 2, usage: usage,
	})
	require.Equal(t, usage, u.childSessions["m1$$c1"])

	u.applyChildSessionUsage(childSessionUsageMsg{
		parentID: "other", childID: "m1$$c1",
		generation: generation, epoch: 2, usage: childUsage{cost: 9},
	})
	require.Equal(t, usage, u.childSessions["m1$$c1"], "a stale parent is discarded")

	u.applyChildSessionUsage(childSessionUsageMsg{
		parentID: "parent", childID: "m1$$c1",
		generation: generation, epoch: 2, usage: childUsage{cost: 9},
		err: context.Canceled,
	})
	require.Equal(t, usage, u.childSessions["m1$$c1"], "a failed fetch is discarded")

	u.resetChildSessions()
	u.applyChildSessionUsage(childSessionUsageMsg{
		parentID: "parent", childID: "m1$$c1",
		generation: generation, epoch: 0, usage: usage,
	})
	require.Empty(t, u.childSessions, "a fetch from before a reset is discarded")
}

func TestSubAgentStatusesJoinsChildUsage(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &childSessionTestWorkspace{cfg: testSubAgentConfig()}
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(item)
	u.childSessions["m1$$c1"] = childUsage{promptTokens: 100, completionTokens: 20, cost: 0.5}

	statuses := u.subAgentStatuses()
	require.Len(t, statuses, 1)
	require.Equal(t, "m1$$c1", statuses[0].ChildSessionID)
	require.True(t, statuses[0].HasUsage)
	require.Equal(t, int64(120), statuses[0].Usage.contextUsed())
	require.Equal(t, 0.5, statuses[0].Usage.cost)
}

func TestFetchChildSessionReturnsUsage(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &childSessionTestWorkspace{
		cfg: testSubAgentConfig(),
		sessions: map[string]session.Session{
			"m1$$c1": {ID: "m1$$c1", PromptTokens: 100, CompletionTokens: 20, Cost: 0.5},
		},
	}
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()

	cmd := u.fetchChildSession("m1$$c1")
	require.NotNil(t, cmd)
	msg, ok := cmd().(childSessionUsageMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.Equal(t, "parent", msg.parentID)
	require.Equal(t, "m1$$c1", msg.childID)
	require.Equal(t, childUsage{promptTokens: 100, completionTokens: 20, cost: 0.5}, msg.usage)
}

func TestSubAgentStatusesResolvesModelInfo(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &childSessionTestWorkspace{cfg: testSubAgentConfig()}
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	item.SetRunInfo("mock/reasoner", "high")
	u.chat.AppendMessages(item)

	statuses := u.subAgentStatuses()
	require.Len(t, statuses, 1)
	require.Equal(t, "Mock Reasoner", statuses[0].ModelName)
	require.Equal(t, "Mock", statuses[0].ProviderName)
	require.Equal(t, int64(200_000), statuses[0].ContextWindow)
	require.Equal(t, "high", statuses[0].Reasoning)
}

func TestSubAgentsInfoOmitsWhenNoRoom(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	require.Empty(t, u.subAgentsInfo([]subAgentView{{
		DispatchStatus: chat.DispatchStatus{Label: "akiko-bugs"},
	}}, 40, 0, false))
}

// The task index keeps one row per label, newest run winning, and lists
// running tasks before finished ones.
func TestTaskViewsDedupesAndOrders(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}

	old := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	old.MarkDispatchReportedAt(message.SubAgentReport{Label: "akiko-bugs", State: message.SubAgentReportFinished}, time.Now().Add(-time.Minute))
	done := replayDispatchItem(t, u.com.Styles, "m2", "c2", "sarah-done", false)
	done.MarkDispatchReportedAt(message.SubAgentReport{Label: "sarah-done", State: message.SubAgentReportFinished}, time.Now())
	running := replayDispatchItem(t, u.com.Styles, "m3", "c3", "akiko-bugs", false)

	u.chat.AppendMessages(old, done, running)
	u.tasks.bump()

	views := u.taskViews()
	require.Len(t, views, 2, "a reused label replaces the older run")
	require.Equal(t, "akiko-bugs", views[0].Label)
	require.True(t, views[0].Running, "running tasks come first")
	require.Equal(t, "sarah-done", views[1].Label)
}

// Reads rebuild the index only after a task-relevant change moved the
// revision.
func TestTaskIndexIsRevisionGated(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}
	first := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(first)
	u.tasks.bump()

	require.Len(t, u.taskViews(), 1)
	built := u.tasks.built

	second := replayDispatchItem(t, u.com.Styles, "m2", "c2", "sarah-speedy", false)
	u.chat.AppendMessages(second)
	require.Len(t, u.taskViews(), 1, "no rebuild without a revision bump")
	require.Equal(t, built, u.tasks.built)

	u.tasks.bump()
	require.Len(t, u.taskViews(), 2)
}

// Lazy usage loading skips cached children and dedupes in-flight fetches.
func TestFetchTaskUsageSkipsCachedAndInFlight(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &childSessionTestWorkspace{cfg: testSubAgentConfig()}
	u.session = &session.Session{ID: "parent"}
	u.resetChildSessions()
	u.childSessions["m1$$c1"] = childUsage{promptTokens: 10}

	cmd := u.fetchTaskUsage([]string{"m1$$c1", "m2$$c2"})
	require.NotNil(t, cmd)
	require.False(t, u.tasks.inFlight["m1$$c1"], "a cached child is not fetched")
	require.True(t, u.tasks.inFlight["m2$$c2"])
	require.Nil(t, u.fetchTaskUsage([]string{"m2$$c2"}), "an in-flight fetch is not repeated")
}

// countRunning and runningSubAgents agree, and only running rows count.
func TestCountRunning(t *testing.T) {
	t.Parallel()

	statuses := []subAgentView{
		{DispatchStatus: chat.DispatchStatus{Label: "a", Running: true}},
		{DispatchStatus: chat.DispatchStatus{Label: "b"}},
		{DispatchStatus: chat.DispatchStatus{Label: "c", Running: true}},
	}
	require.Equal(t, 2, countRunning(statuses))
	require.Zero(t, countRunning(nil))

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}
	u.chat.AppendMessages(replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false))
	u.tasks.bump()
	require.Equal(t, countRunning(u.subAgentStatuses()), u.runningSubAgents())
}

// Retention drops only finished rows past the window; running rows stay.
func TestSubAgentStatusesRetention(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}

	retained := replayDispatchItem(t, u.com.Styles, "m1", "c1", "retained", false)
	retained.MarkDispatchReportedAt(message.SubAgentReport{Label: "retained", State: message.SubAgentReportFinished}, time.Now().Add(-4*time.Minute))
	expired := replayDispatchItem(t, u.com.Styles, "m2", "c2", "expired", false)
	expired.MarkDispatchReportedAt(message.SubAgentReport{Label: "expired", State: message.SubAgentReportFinished}, time.Now().Add(-6*time.Minute))
	running := replayDispatchItem(t, u.com.Styles, "m3", "c3", "running", false)

	u.chat.AppendMessages(retained, expired, running)
	u.tasks.bump()

	statuses := u.subAgentStatuses()
	labels := make([]string, len(statuses))
	for i, status := range statuses {
		labels[i] = status.Label
	}
	require.ElementsMatch(t, []string{"retained", "running"}, labels)
	require.Equal(t, 1, countRunning(statuses))
	require.Equal(t, countRunning(statuses), u.runningSubAgents())

	running.MarkDispatchReportedAt(message.SubAgentReport{Label: "running", State: message.SubAgentReportFinished}, time.Now())
	u.tasks.bump()
	require.Zero(t, countRunning(u.subAgentStatuses()), "a report clears the running count")
}

// A refused dispatch leaves no task row, so it cannot inflate the count.
func TestSubAgentStatusesOmitsFailedResults(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}
	u.chat.AppendMessages(replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", true))
	u.tasks.bump()

	require.Empty(t, u.subAgentStatuses())
}
