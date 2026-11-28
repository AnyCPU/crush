package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func renderAssistantInfo(t *testing.T, reasoning string, width int) string {
	t.Helper()
	sty := styles.CharmtonePantera()
	cfg := &config.Config{
		Providers: csync.NewMap[string, config.ProviderConfig](),
		Models: map[config.SelectedModelType]config.SelectedModel{
			config.SelectedModelTypeLarge: {
				Provider:        "test-provider",
				Model:           "model-id",
				ReasoningEffort: "high",
			},
		},
	}
	cfg.Providers.Set("test-provider", config.ProviderConfig{
		ID:   "test-provider",
		Name: "Test Provider",
	})
	msg := &message.Message{
		Provider:  "test-provider",
		Model:     "model-id",
		ModelName: "Test Model",
		Parts: []message.ContentPart{message.Finish{
			Reason:    message.FinishReasonEndTurn,
			Time:      75,
			Reasoning: reasoning,
		}},
	}
	return ansi.Strip(NewAssistantInfoItem(&sty, msg, cfg, time.Unix(0, 0)).Render(width))
}

func TestAssistantInfoShowsReasoning(t *testing.T) {
	t.Parallel()

	out := renderAssistantInfo(t, "low", 120)
	require.Contains(t, out, "Test Model via Test Provider")
	require.Contains(t, out, "with reasoning low")
	require.NotContains(t, out, "with reasoning high")
	require.Contains(t, out, "in 1m15s")
}

func TestAssistantInfoLowercasesReasoning(t *testing.T) {
	t.Parallel()

	out := renderAssistantInfo(t, "xhigh", 120)
	require.Contains(t, out, "with reasoning x-high")
}

func TestAssistantInfoOmitsMissingReasoning(t *testing.T) {
	t.Parallel()

	out := renderAssistantInfo(t, "", 120)
	require.NotContains(t, out, "with reasoning")
	require.Contains(t, out, "in 1m15s")
}

// Narrow panes keep the duration by dropping the optional reasoning phrase.
func TestAssistantInfoDropsReasoningBeforeDuration(t *testing.T) {
	t.Parallel()

	out := renderAssistantInfo(t, "high", 50)
	require.NotContains(t, out, "with reasoning")
	require.Contains(t, out, "in 1m15s")
	for _, line := range strings.Split(out, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(line), 50, "line %q", line)
	}
}
