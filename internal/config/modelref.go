package config

import (
	"cmp"
	"strings"
)

// ModelRef is a provider/model reference resolved for display. Unknown
// providers and models fall back to their raw IDs; Resolved reports whether
// the catalog supplied the display names and context window.
type ModelRef struct {
	ProviderID    string
	ModelID       string
	ProviderName  string
	ModelName     string
	ContextWindow int64
	Resolved      bool
}

// ResolveModelRef splits a provider/model reference and resolves its display
// names and context window from config. Provider IDs are checked longest
// first, so a provider ID may itself contain a slash. A nil config or an
// unknown provider/model degrades to the raw IDs.
func ResolveModelRef(cfg *Config, ref string) ModelRef {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ModelRef{}
	}
	providerID, modelID := splitModelRef(cfg, ref)
	out := ModelRef{
		ProviderID:   providerID,
		ModelID:      modelID,
		ProviderName: providerID,
		ModelName:    modelID,
	}
	if cfg == nil || cfg.Providers == nil || providerID == "" {
		return out
	}
	provider, ok := cfg.Providers.Get(providerID)
	if !ok {
		return out
	}
	out.ProviderName = cmp.Or(provider.Name, provider.ID)
	model := cfg.GetModel(providerID, modelID)
	if model == nil {
		return out
	}
	out.ModelName = cmp.Or(model.Name, model.ID)
	out.ContextWindow = model.ContextWindow
	out.Resolved = true
	return out
}

func splitModelRef(cfg *Config, ref string) (providerID, modelID string) {
	if cfg != nil && cfg.Providers != nil {
		best := ""
		for id := range cfg.Providers.Seq2() {
			if len(id) > len(best) && strings.HasPrefix(ref, id+"/") {
				best = id
			}
		}
		if best != "" {
			return best, strings.TrimPrefix(ref, best+"/")
		}
	}
	if provider, model, ok := strings.Cut(ref, "/"); ok {
		return provider, model
	}
	return "", ref
}
