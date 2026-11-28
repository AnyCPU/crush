package proto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/message"
)

// TestMessageUnmarshalSkipsUnknownPartType guards that a part type from a
// newer server is dropped on its own instead of failing the whole decode.
func TestMessageUnmarshalSkipsUnknownPartType(t *testing.T) {
	t.Parallel()

	const data = `{"id":"m-1","role":"assistant","parts":[` +
		`{"type":"text","data":{"text":"hello"}},` +
		`{"type":"future_widget","data":{"blob":"x"}}]}`

	var msg Message
	require.NoError(t, json.Unmarshal([]byte(data), &msg))
	require.Equal(t, []ContentPart{TextContent{Text: "hello"}}, msg.Parts)
}

// A finish part keeps the reasoning effort that produced the turn.
func TestFinishKeepsReasoning(t *testing.T) {
	t.Parallel()

	const data = `{"id":"m-1","role":"assistant","parts":[` +
		`{"type":"finish","data":{"reason":"end_turn","time":10,"reasoning":"low"}}]}`

	var msg Message
	require.NoError(t, json.Unmarshal([]byte(data), &msg))
	require.Equal(t, []ContentPart{Finish{
		Reason:    FinishReasonEndTurn,
		Time:      10,
		Reasoning: "low",
	}}, msg.Parts)
}

// A subagent report keeps the model and effort it names across the wire.
// A subagent report keeps the run, state, and run info it names across the
// wire.
func TestSubAgentReportKeepsRunInfo(t *testing.T) {
	t.Parallel()

	const data = `{"id":"m-1","role":"user","parts":[` +
		`{"type":"sub_agent_report","data":{"label":"audit","output":"done",` +
		`"failed":true,"run_id":"child#2","state":"stopped","detail":"stop reason",` +
		`"model":"mock/reasoner","reasoning":"high"}}]}`

	var msg Message
	require.NoError(t, json.Unmarshal([]byte(data), &msg))
	require.Equal(t, []ContentPart{SubAgentReport{
		Label:     "audit",
		Output:    "done",
		Failed:    true,
		RunID:     "child#2",
		State:     message.SubAgentReportStopped,
		Detail:    "stop reason",
		Model:     "mock/reasoner",
		Reasoning: "high",
	}}, msg.Parts)
}
