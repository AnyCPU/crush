package dialog

import (
	"strings"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

type commandsTestWorkspace struct {
	workspace.Workspace
	cfg *config.Config
}

func (w *commandsTestWorkspace) Config() *config.Config { return w.cfg }

func newCommandsForTest(t *testing.T, hasSession bool, taskCount int, canToggleSubagents bool) *Commands {
	t.Helper()
	sty := styles.CharmtonePantera()
	dialog, err := NewCommands(
		&common.Common{
			Workspace: &commandsTestWorkspace{cfg: &config.Config{
				Options: &config.Options{TUI: &config.TUIOptions{}},
			}},
			Styles: &sty,
		},
		"session-1", hasSession, false, false, taskCount, canToggleSubagents, false, nil, nil,
	)
	require.NoError(t, err)
	return dialog
}

func findCommand(cmds []*CommandItem, id string) *CommandItem {
	for _, cmd := range cmds {
		if cmd.ID() == id {
			return cmd
		}
	}
	return nil
}

func TestCommandsTasksOnlyWithSession(t *testing.T) {
	t.Parallel()

	without := newCommandsForTest(t, false, 0, false)
	require.Nil(t, findCommand(without.defaultCommands(), "tasks"),
		"the Tasks command needs a session")

	with := newCommandsForTest(t, true, 0, false)
	require.NotNil(t, findCommand(with.defaultCommands(), "tasks"))
}

func TestCommandsTasksRunningCountAndAliases(t *testing.T) {
	t.Parallel()

	c := newCommandsForTest(t, true, 2, false)
	tasks := findCommand(c.defaultCommands(), "tasks")
	require.NotNil(t, tasks)
	require.Contains(t, tasks.title, "2 running")
	require.Equal(t, "alt+t", tasks.Shortcut())
	require.Contains(t, tasks.Filter(), "subagents")
	require.Contains(t, tasks.Filter(), "agents")

	action, ok := tasks.action.(ActionOpenDialog)
	require.True(t, ok)
	require.Equal(t, TasksID, action.DialogID)
	require.True(t, strings.Contains(tasks.title, "Tasks"))
}

func TestCommandsToggleSubagentsOnlyWhenAvailable(t *testing.T) {
	t.Parallel()

	hidden := newCommandsForTest(t, true, 0, false)
	require.Nil(t, findCommand(hidden.defaultCommands(), "toggle_subagents"))

	shown := newCommandsForTest(t, true, 0, true)
	item := findCommand(shown.defaultCommands(), "toggle_subagents")
	require.NotNil(t, item)
	require.Equal(t, "Toggle Subagents", item.title)
	require.Equal(t, "alt+shift+t", item.Shortcut())
	require.Contains(t, item.Filter(), "Collapse")

	_, ok := item.action.(ActionToggleSubagents)
	require.True(t, ok)
}

func TestCommandsCycleReasoningEffort(t *testing.T) {
	t.Parallel()

	newDialog := func(t *testing.T, model catwalk.Model, sel config.SelectedModel) *Commands {
		t.Helper()

		providers := csync.NewMap[string, config.ProviderConfig]()
		providers.Set("test-provider", config.ProviderConfig{
			ID:     "test-provider",
			Models: []catwalk.Model{model},
		})
		sel.Provider = "test-provider"
		sel.Model = model.ID
		cfg := &config.Config{
			Options:   &config.Options{TUI: &config.TUIOptions{}},
			Providers: providers,
			Agents:    map[string]config.Agent{config.AgentCoder: {Model: config.SelectedModelTypeLarge}},
			Models: map[config.SelectedModelType]config.SelectedModel{
				config.SelectedModelTypeLarge: sel,
			},
		}
		sty := styles.CharmtonePantera()
		d, err := NewCommands(
			&common.Common{
				Workspace: &commandsTestWorkspace{cfg: cfg},
				Styles:    &sty,
			},
			"session-1", true, false, false, 0, false, false, nil, nil,
		)
		require.NoError(t, err)
		return d
	}

	t.Run("effort levels", func(t *testing.T) {
		t.Parallel()

		d := newDialog(t, catwalk.Model{
			ID: "reasoner",
			Reasoning: catwalk.Reasoning{
				Thinking:     catwalk.ThinkingToggleable,
				EffortLevels: catwalk.NewEffortLevels("low", "high"),
			},
		}, config.SelectedModel{ReasoningEffort: "low"})

		item := findCommand(d.defaultCommands(), "cycle_reasoning_effort")
		require.NotNil(t, item)
		require.Equal(t, "alt+e", item.Shortcut())
		_, ok := item.action.(ActionCycleReasoningEffort)
		require.True(t, ok)
	})

	t.Run("thinking toggle", func(t *testing.T) {
		t.Parallel()

		d := newDialog(t, catwalk.Model{
			ID: "thinker",
			Reasoning: catwalk.Reasoning{
				Thinking: catwalk.ThinkingToggleable,
			},
		}, config.SelectedModel{})

		item := findCommand(d.defaultCommands(), "toggle_thinking")
		require.NotNil(t, item)
		require.Equal(t, "alt+e", item.Shortcut())
	})
}
