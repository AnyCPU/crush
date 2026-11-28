package config

import (
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/stretchr/testify/require"
)

func testModelRefConfig() *Config {
	providers := csync.NewMap[string, ProviderConfig]()
	providers.Set("mock", ProviderConfig{
		ID:   "mock",
		Name: "Mock",
		Models: []catwalk.Model{
			{ID: "reasoner", Name: "Mock Reasoner", ContextWindow: 200_000},
		},
	})
	providers.Set("openrouter", ProviderConfig{ID: "openrouter", Name: "OpenRouter"})
	providers.Set("my/proxy", ProviderConfig{
		ID:   "my/proxy",
		Name: "Proxy",
		Models: []catwalk.Model{
			{ID: "model", Name: "Proxy Model", ContextWindow: 1_000},
		},
	})
	providers.Set("openai", ProviderConfig{
		ID:   "openai",
		Name: "OpenAI",
		ChatGPTModels: []catwalk.Model{
			{ID: "gpt-5", Name: "GPT-5", ContextWindow: 400_000},
		},
	})
	return &Config{Providers: providers}
}

func TestResolveModelRef(t *testing.T) {
	t.Parallel()

	cfg := testModelRefConfig()
	tests := []struct {
		name         string
		ref          string
		wantProvider string
		wantModel    string
		wantPName    string
		wantMName    string
		wantWindow   int64
		wantResolved bool
	}{
		{
			name:         "resolved model",
			ref:          "mock/reasoner",
			wantProvider: "mock",
			wantModel:    "reasoner",
			wantPName:    "Mock",
			wantMName:    "Mock Reasoner",
			wantWindow:   200_000,
			wantResolved: true,
		},
		{
			name:         "model ID with slashes",
			ref:          "openrouter/anthropic/claude-sonnet-4",
			wantProvider: "openrouter",
			wantModel:    "anthropic/claude-sonnet-4",
			wantPName:    "OpenRouter",
			wantMName:    "anthropic/claude-sonnet-4",
		},
		{
			name:         "provider ID with slash",
			ref:          "my/proxy/model",
			wantProvider: "my/proxy",
			wantModel:    "model",
			wantPName:    "Proxy",
			wantMName:    "Proxy Model",
			wantWindow:   1_000,
			wantResolved: true,
		},
		{
			name:         "subscription model",
			ref:          "openai/gpt-5",
			wantProvider: "openai",
			wantModel:    "gpt-5",
			wantPName:    "OpenAI",
			wantMName:    "GPT-5",
			wantWindow:   400_000,
			wantResolved: true,
		},
		{
			name:         "unknown provider",
			ref:          "ghost/reasoner",
			wantProvider: "ghost",
			wantModel:    "reasoner",
			wantPName:    "ghost",
			wantMName:    "reasoner",
		},
		{
			name:         "missing model",
			ref:          "mock/missing",
			wantProvider: "mock",
			wantModel:    "missing",
			wantPName:    "Mock",
			wantMName:    "missing",
		},
		{
			name:      "bare model",
			ref:       "just-model",
			wantModel: "just-model",
			wantMName: "just-model",
		},
		{name: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveModelRef(cfg, tt.ref)
			require.Equal(t, tt.wantProvider, got.ProviderID)
			require.Equal(t, tt.wantModel, got.ModelID)
			require.Equal(t, tt.wantPName, got.ProviderName)
			require.Equal(t, tt.wantMName, got.ModelName)
			require.Equal(t, tt.wantWindow, got.ContextWindow)
			require.Equal(t, tt.wantResolved, got.Resolved)
		})
	}
}

func TestResolveModelRefNilConfig(t *testing.T) {
	t.Parallel()

	got := ResolveModelRef(nil, "mock/reasoner")
	require.Equal(t, "mock", got.ProviderID)
	require.Equal(t, "reasoner", got.ModelID)
	require.Equal(t, "mock", got.ProviderName)
	require.Equal(t, "reasoner", got.ModelName)
	require.Zero(t, got.ContextWindow)
	require.False(t, got.Resolved)
}
