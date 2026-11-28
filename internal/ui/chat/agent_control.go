package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/agent"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
)

// NewAgentControlToolMessageItem renders agent_send, agent_status, and agent_stop.
func NewAgentControlToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) ToolMessageItem {
	return newBaseToolMessageItem(sty, toolCall, result, &AgentControlToolRenderContext{}, canceled)
}

// AgentControlToolRenderContext renders calls addressed to a subagent.
type AgentControlToolRenderContext struct{}

// RenderTool implements the [ToolRenderer] interface.
func (r *AgentControlToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	name := prettifyToolName(opts.ToolCall.Name)
	if opts.IsStreamingInput() {
		return pendingTool(sty, name, opts.Anim, opts.Compact)
	}

	label, prose := agentControlParts(opts.ToolCall)
	var header string
	if label != "" {
		model, reasoning := runInfoFromResult(opts.Result)
		header = subagentHeader(sty, subagentHeaderInfo{
			Status:    opts.Status,
			Name:      name,
			Label:     label,
			Model:     model,
			Reasoning: reasoning,
		}, cappedWidth, opts)
	} else {
		header = toolHeader(sty, opts.Status, name, cappedWidth, opts)
	}
	if opts.Compact {
		return header
	}

	if earlyState, ok := toolEarlyStateContent(sty, opts, cappedWidth); ok {
		return joinToolParts(header, earlyState)
	}

	bodyWidth := cappedWidth - toolBodyLeftPaddingTotal
	if prose != "" {
		return joinToolParts(header, sty.Tool.Body.Render(agentMessageContent(sty, prose, bodyWidth, opts.ExpandedContent)))
	}
	if rows := agentStatusRows(sty, opts.Result, bodyWidth); rows != "" {
		return joinToolParts(header, sty.Tool.Body.Render(rows))
	}
	if opts.HasResult() && opts.Result.Content != "" {
		body := renderToolResultTextContent(sty, opts.Result.Content, toolResultContentWidths{Body: bodyWidth, Diff: cappedWidth}, opts.ExpandedContent)
		return joinToolParts(header, body)
	}
	return header
}

// agentControlParts returns the addressed label and the prose to show: a message, a stop reason, or none.
func agentControlParts(tc message.ToolCall) (label, prose string) {
	switch tc.Name {
	case agent.AgentSendToolName:
		var p agent.AgentSendParams
		_ = json.Unmarshal([]byte(tc.Input), &p)
		return p.Label, p.Message
	case agent.AgentStopToolName:
		var p agent.AgentStopParams
		_ = json.Unmarshal([]byte(tc.Input), &p)
		return p.Label, p.Reason
	default:
		var p agent.AgentStatusParams
		_ = json.Unmarshal([]byte(tc.Input), &p)
		return p.Label, ""
	}
}

// agentMessageContent wraps prose and collapses it like tool output.
func agentMessageContent(sty *styles.Styles, text string, width int, expanded bool) string {
	width = min(width, maxTextWidth)
	lines := strings.Split(sty.Tool.AgentMessage.Width(width).Render(strings.TrimSpace(text)), "\n")
	maxLines := collapsedMaxLines(len(lines))
	if expanded || len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	// The hint takes the prose's own style rather than the tool-output
	// truncation bar, whose background stood out under unshaded text.
	hidden := sty.Tool.AgentMessage.
		Render(fmt.Sprintf(assistantMessageTruncateFormat, len(lines)-maxLines))
	return strings.Join(append(lines[:maxLines], hidden), "\n")
}

// agentStatusRows draws an agent_status result as an aligned two-line row
// per subagent, or returns "" when the result carries no status metadata.
func agentStatusRows(sty *styles.Styles, result *message.ToolResult, width int) string {
	var meta agent.AgentStatusResponseMetadata
	if result == nil || json.Unmarshal([]byte(result.Metadata), &meta) != nil || len(meta.Agents) == 0 {
		return ""
	}
	tasks := make([]common.AgentTask, len(meta.Agents))
	for i, a := range meta.Agents {
		tasks[i] = common.AgentTask{
			Label:          a.Label,
			State:          a.State,
			Detail:         a.Detail,
			Access:         a.Access,
			ToolCalls:      a.ToolCalls,
			Timing:         a.Timing,
			Model:          a.Model,
			Reasoning:      a.Reasoning,
			ModelName:      a.ModelName,
			ProviderName:   a.ProviderName,
			ContextWindow:  a.ContextWindow,
			ContextUsed:    a.ContextUsed,
			EstimatedUsage: a.EstimatedUsage,
			Compacted:      a.Compacted,
			Cost:           a.Cost,
			HasUsage:       a.HasUsage,
		}
	}
	return common.AgentTaskRows(sty, tasks, width, time.Now())
}

func agentStateIcon(sty *styles.Styles, state agent.SubagentState) string {
	return common.AgentStateIcon(sty, state)
}
