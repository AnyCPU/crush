package common

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestFormatTokensAndCostPrefixesEstimatedUsage(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()

	rendered := formatTokensAndCost(&sty, 120, 1000, 0, true)
	actual := ansi.Strip(rendered)

	require.Contains(t, actual, "~12%")
	require.Contains(t, actual, "(120)")
	require.Contains(t, actual, "$0.00")
	require.True(t, strings.Contains(rendered, sty.ModelInfo.TokenPercentage.Render("~12%")))
}

func TestFormatTokensAndCostOmitsEstimatedPrefix(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()

	actual := ansi.Strip(formatTokensAndCost(&sty, 120, 1000, 0, false))

	require.Contains(t, actual, "12%")
	require.NotContains(t, actual, "~12%")
}

func TestFormatSubAgentUsageRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tokens    int64
		window    int64
		cost      float64
		estimated bool
		compacted bool
		want      string
	}{
		{name: "all zero", want: "-"},
		{name: "zero tokens", cost: 0.12, want: "- $0.12"},
		{name: "zero cost", tokens: 84_200, window: 200_000, want: "42% (84200) -"},
		{name: "unknown window", tokens: 84_200, cost: 0.12, want: "(84200) $0.12"},
		{name: "full", tokens: 84_200, window: 200_000, cost: 0.12, want: "42% (84200) $0.12"},
		{name: "estimated", tokens: 84_200, window: 200_000, cost: 0.12, estimated: true, want: "~42% (84200) $0.12"},
		{name: "compacted", tokens: 84_200, window: 200_000, cost: 0.12, compacted: true, want: "(84200) $0.12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := FormatSubAgentUsage(tt.tokens, tt.window, tt.cost, tt.estimated, tt.compacted)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestSubAgentInfoBlockRendersRows(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	block := ansi.Strip(SubAgentInfoBlock(&sty, SubAgentInfo{
		ModelName:      "Mock Reasoner",
		ProviderName:   "Mock",
		Reasoning:      "xhigh",
		ContextUsed:    84_200,
		ContextWindow:  200_000,
		Cost:           0.12,
		EstimatedUsage: true,
		HasUsage:       true,
	}, 40))

	lines := strings.Split(block, "\n")
	require.Len(t, lines, 4)
	require.Equal(t, "  Mock Reasoner", strings.TrimRight(lines[0], " "))
	require.Equal(t, "  via Mock", strings.TrimRight(lines[1], " "))
	require.Equal(t, "  reasoning xhigh", strings.TrimRight(lines[2], " "))
	require.Equal(t, "  ~42% (84200) $0.12", strings.TrimRight(lines[3], " "))
	require.NotContains(t, block, "model=")
	require.NotContains(t, block, "reasoning=")
}

func TestSubAgentInfoBlockOmitsUnknownRows(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	block := ansi.Strip(SubAgentInfoBlock(&sty, SubAgentInfo{
		ModelName:   "Mock Reasoner",
		ContextUsed: 120,
		Cost:        0.01,
		HasUsage:    true,
	}, 40))

	lines := strings.Split(block, "\n")
	require.Len(t, lines, 2)
	require.Equal(t, "  Mock Reasoner", strings.TrimRight(lines[0], " "))
	require.Equal(t, "  (120) $0.01", strings.TrimRight(lines[1], " "))
	require.NotContains(t, block, "%")
	require.NotContains(t, block, "via")
	require.NotContains(t, block, "reasoning")
}

func TestSubAgentInfoBlockOmitsEmptyUsage(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	block := ansi.Strip(SubAgentInfoBlock(&sty, SubAgentInfo{
		ModelName: "Mock",
		HasUsage:  true,
	}, 40))

	lines := strings.Split(block, "\n")
	require.Len(t, lines, 1)
	require.Equal(t, "  Mock", strings.TrimRight(lines[0], " "))
}

func TestSubAgentInfoBlockTruncatesWideText(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	const width = 20
	block := ansi.Strip(SubAgentInfoBlock(&sty, SubAgentInfo{
		ModelName:    "A very long model name that will not fit",
		ProviderName: "A very long provider name",
	}, width))

	lines := strings.Split(block, "\n")
	require.GreaterOrEqual(t, len(lines), 2)
	for _, line := range lines {
		require.LessOrEqual(t, ansi.StringWidth(line), width)
	}
	require.Contains(t, block, "…")
}

func TestSubAgentInfoBlockDropsTokensBeforeCost(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	block := ansi.Strip(SubAgentInfoBlock(&sty, SubAgentInfo{
		ModelName:     "Mock",
		ContextUsed:   84_200,
		ContextWindow: 200_000,
		Cost:          0.12,
		HasUsage:      true,
	}, 16))

	require.NotContains(t, block, "%")
	require.Contains(t, block, "$0.12")
}

func TestStatusFitsNarrowWidth(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()

	for _, tc := range []struct {
		name string
		opts StatusOpts
		want string
	}{
		{"long title", StatusOpts{Icon: "●", Title: "thermo-nuclear-code-review"}, "● thermo-nucl…"},
		{"title squeezes description", StatusOpts{Icon: "●", Title: "cloudflare-mcp", Description: "error"}, "● cloudflare-…"},
		{"fits", StatusOpts{Icon: "●", Title: "jj", Description: "2 tools"}, "● jj 2 tools"},
		{"extra content keeps its room", StatusOpts{Icon: "●", Title: "typescript-lsp", ExtraContent: "E3"}, "● typescri… E3"},
		{"extra content dropped when it crowds the title", StatusOpts{Icon: "●", Title: "typescript-lsp", ExtraContent: "E3 W12 I4 H9"}, "● typescript-…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Status(&sty, tc.opts, 14)
			require.Equal(t, tc.want, ansi.Strip(got))
			require.LessOrEqual(t, ansi.StringWidth(got), 14)
		})
	}
}
