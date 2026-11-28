package model

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestToggleSubAgentsCollapsed(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.session = &session.Session{ID: "parent"}

	require.False(t, u.toggleSubAgentsCollapsed(), "nothing to toggle without a subagent")

	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(item)
	u.tasks.bump()

	require.True(t, u.canToggleSubAgents())
	require.True(t, u.toggleSubAgentsCollapsed())
	require.True(t, u.subAgentsCollapsed)
	require.True(t, u.toggleSubAgentsCollapsed())
	require.False(t, u.subAgentsCollapsed)

	u.isCompact = true
	require.False(t, u.canToggleSubAgents(), "the widget lives in the sidebar")
}

func TestSubAgentsCollapsedInfo(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	require.Empty(t, u.subAgentsCollapsedInfo(nil, 40), "nothing retained means no header")

	statuses := []subAgentView{
		{DispatchStatus: chat.DispatchStatus{Label: "a", Running: true}},
		{DispatchStatus: chat.DispatchStatus{Label: "b", Running: true}},
		{DispatchStatus: chat.DispatchStatus{Label: "c"}},
		{DispatchStatus: chat.DispatchStatus{Label: "d"}},
		{DispatchStatus: chat.DispatchStatus{Label: "e"}},
	}

	out := u.subAgentsCollapsedInfo(statuses, 29)
	plain := ansi.Strip(out)
	require.Contains(t, plain, "Subagents 2 (5)")
	require.Contains(t, plain, "▸")
	require.NotContains(t, plain, "▾")
	require.NotContains(t, plain, "active")
	require.LessOrEqual(t, ansi.StringWidth(out), 29)

	zero := ansi.Strip(u.subAgentsCollapsedInfo(statuses[2:], 40))
	require.Contains(t, zero, "Subagents 0 (3)")

	narrow := ansi.Strip(u.subAgentsCollapsedInfo(statuses, 12))
	require.Equal(t, "▸ Sub… 2 (5)", narrow, "the label yields before the count")
	require.LessOrEqual(t, ansi.StringWidth(narrow), 12)
}

func TestSubAgentsInfoMarkerOnlyInSidebar(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	statuses := []subAgentView{{DispatchStatus: chat.DispatchStatus{Label: "akiko-bugs"}}}

	section := ansi.Strip(u.subAgentsInfo(statuses, 40, 1, true))
	require.Contains(t, section, "▾")
	require.Contains(t, section, "Subagents 0 (1)")

	compact := ansi.Strip(u.subAgentsInfo(statuses, 40, 1, false))
	require.NotContains(t, compact, "▾", "the compact details panel has no collapse marker")
	require.NotContains(t, compact, "0 (1)", "the compact details panel has no count")
	require.True(t, strings.HasPrefix(compact, "Subagents"), compact)
}

// A capped row list still counts every retained agent in the header.
func TestSubAgentsInfoCountsAllRetainedWhenTruncated(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	statuses := []subAgentView{
		{DispatchStatus: chat.DispatchStatus{Label: "a"}},
		{DispatchStatus: chat.DispatchStatus{Label: "b"}},
		{DispatchStatus: chat.DispatchStatus{Label: "c"}},
		{DispatchStatus: chat.DispatchStatus{Label: "d"}},
		{DispatchStatus: chat.DispatchStatus{Label: "e"}},
	}

	out := ansi.Strip(u.subAgentsInfo(statuses, 40, 2, true))
	require.Contains(t, out, "Subagents 0 (5)")
	require.Contains(t, out, "…and 4 more")
}

func TestSubagentToggleBindings(t *testing.T) {
	t.Parallel()

	km := DefaultKeyMap()
	ctrlT := tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
	altT := tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt}
	altShiftT := tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt | tea.ModShift}

	require.True(t, key.Matches(altT, km.Tasks))
	require.True(t, key.Matches(altShiftT, km.Chat.ToggleSubagents))
	require.False(t, key.Matches(altShiftT, km.Chat.TogglePills))
	require.False(t, key.Matches(ctrlT, km.Chat.ToggleSubagents))
	require.True(t, key.Matches(ctrlT, km.Chat.TogglePills))
}

func TestTasksKeyOpensDialog(t *testing.T) {
	t.Parallel()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()
	u.session = &session.Session{ID: "parent"}

	_, _ = u.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt})
	require.True(t, u.dialog.ContainsDialog(dialog.TasksID))
}

func TestTasksKeyNeedsSession(t *testing.T) {
	t.Parallel()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()

	_, _ = u.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt})
	require.False(t, u.dialog.ContainsDialog(dialog.TasksID))
}

func TestToggleSubagentsKeyCollapsesWidget(t *testing.T) {
	t.Parallel()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()
	u.session = &session.Session{ID: "parent"}
	item := replayDispatchItem(t, u.com.Styles, "m1", "c1", "akiko-bugs", false)
	u.chat.AppendMessages(item)
	u.tasks.bump()

	_, _ = u.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt | tea.ModShift})
	require.True(t, u.subAgentsCollapsed)

	_, _ = u.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt | tea.ModShift})
	require.False(t, u.subAgentsCollapsed)
}
