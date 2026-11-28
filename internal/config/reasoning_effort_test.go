package config

import (
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/stretchr/testify/require"
)

func TestConfig_ValidateReasoningEffort(t *testing.T) {
	t.Parallel()

	newConfig := func(models ...catwalk.Model) *Config {
		return &Config{
			Providers: csync.NewMapFrom(map[string]ProviderConfig{
				"openai": {
					ID:     "openai",
					Models: models,
				},
			}),
		}
	}

	t.Run("supported effort passes", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig(catwalk.Model{
			ID: "gpt-5",
			Reasoning: catwalk.Reasoning{
				Thinking:     catwalk.ThinkingToggleable,
				EffortLevels: catwalk.NewEffortLevels("low", "medium", "high"),
			},
		})
		require.NoError(t, cfg.ValidateReasoningEffort("openai", "gpt-5", "high"))
	})

	t.Run("unsupported effort lists accepted values", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig(catwalk.Model{
			ID: "gpt-5",
			Reasoning: catwalk.Reasoning{
				Thinking:     catwalk.ThinkingToggleable,
				EffortLevels: catwalk.NewEffortLevels("low", "medium", "high"),
			},
		})
		err := cfg.ValidateReasoningEffort("openai", "gpt-5", "ultra")
		require.Error(t, err)
		require.Contains(t, err.Error(), "does not support reasoning effort")
		require.Contains(t, err.Error(), `"ultra"`)
		require.Contains(t, err.Error(), "accepted values: low, medium, high")
	})

	t.Run("model without reasoning levels rejects any effort", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig(catwalk.Model{ID: "gpt-4o"})
		err := cfg.ValidateReasoningEffort("openai", "gpt-4o", "low")
		require.Error(t, err)
		require.Contains(t, err.Error(), "does not support reasoning effort")
	})

	t.Run("unknown model errors", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig(catwalk.Model{ID: "gpt-4o"})
		err := cfg.ValidateReasoningEffort("openai", "gpt-5", "low")
		require.Error(t, err)
		require.Contains(t, err.Error(), "not found")
	})

	t.Run("empty effort is rejected like any other value", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig(catwalk.Model{
			ID: "gpt-5",
			Reasoning: catwalk.Reasoning{
				Thinking:     catwalk.ThinkingToggleable,
				EffortLevels: catwalk.NewEffortLevels("low", "medium", "high"),
			},
		})
		require.Error(t, cfg.ValidateReasoningEffort("openai", "gpt-5", ""))
	})
}

func TestEffectiveReasoningEffort(t *testing.T) {
	t.Parallel()

	reasoner := catwalk.Model{
		ID: "reasoner",
		Reasoning: catwalk.Reasoning{
			Thinking:           catwalk.ThinkingToggleable,
			EffortLevels:       catwalk.NewEffortLevels("low", "medium", "high"),
			DefaultEffortLevel: "medium",
		},
	}

	t.Run("selected effort wins when supported", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, "high", EffectiveReasoningEffort(reasoner, SelectedModel{ReasoningEffort: "high"}))
	})

	t.Run("unsupported selected effort falls back to default", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, "medium", EffectiveReasoningEffort(reasoner, SelectedModel{ReasoningEffort: "ultra"}))
	})

	t.Run("empty selected effort uses default", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, "medium", EffectiveReasoningEffort(reasoner, SelectedModel{}))
	})

	t.Run("invalid default falls back to the first level", func(t *testing.T) {
		t.Parallel()
		model := reasoner
		model.Reasoning.DefaultEffortLevel = "ultra"
		require.Equal(t, "low", EffectiveReasoningEffort(model, SelectedModel{ReasoningEffort: "ultra"}))
	})

	t.Run("model without levels returns empty", func(t *testing.T) {
		t.Parallel()
		model := catwalk.Model{Reasoning: catwalk.Reasoning{Thinking: catwalk.ThinkingToggleable}}
		require.Empty(t, EffectiveReasoningEffort(model, SelectedModel{ReasoningEffort: "high"}))
	})

	t.Run("model that cannot reason returns empty", func(t *testing.T) {
		t.Parallel()
		model := catwalk.Model{Reasoning: catwalk.Reasoning{
			Thinking:     catwalk.ThinkingNever,
			EffortLevels: catwalk.NewEffortLevels("low", "high"),
		}}
		require.Empty(t, EffectiveReasoningEffort(model, SelectedModel{ReasoningEffort: "high"}))
	})
}
