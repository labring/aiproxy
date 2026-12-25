package anthropic_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convertOpenAIBody(t *testing.T, body string) *relaymodel.ClaudeRequest {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)

	claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
		ActualModel: "claude-sonnet-4-20250514",
		OriginModel: "claude-sonnet-4-20250514",
		Mode:        mode.ChatCompletions,
	}, req)
	require.NoError(t, err)

	return claudeReq
}

func TestOpenAIConvertRequestGroupsParallelToolResults(t *testing.T) {
	claudeReq := convertOpenAIBody(t, `{"model":"claude-sonnet-4-20250514","messages":[`+
		`{"role":"user","content":"weather in Paris and Tokyo?"},`+
		`{"role":"assistant","tool_calls":[`+
		`{"id":"call_1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"Paris\"}"}},`+
		`{"id":"call_2","type":"function","function":{"name":"weather","arguments":"{\"city\":\"Tokyo\"}"}}]},`+
		`{"role":"tool","tool_call_id":"call_1","content":"sunny"},`+
		`{"role":"tool","tool_call_id":"call_2","content":"rain"},`+
		`{"role":"user","content":"thanks"}]}`)

	roles := make([]string, 0, len(claudeReq.Messages))
	for _, message := range claudeReq.Messages {
		roles = append(roles, message.Role)
	}
	// Claude requires every tool_result of one assistant turn in the user message
	// that follows it, so the two results must not become two user messages.
	assert.Equal(t, []string{"user", "assistant", "user", "user"}, roles)

	results := claudeReq.Messages[2].Content
	require.Len(t, results, 2)
	assert.Equal(t, "tool_result", results[0].Type)
	assert.Equal(t, "call_1", results[0].ToolUseID)
	assert.Equal(t, "sunny", results[0].Content)
	assert.Equal(t, "tool_result", results[1].Type)
	assert.Equal(t, "call_2", results[1].ToolUseID)
	assert.Equal(t, "rain", results[1].Content)
}

func TestOpenAIConvertRequestKeepsSingleToolResult(t *testing.T) {
	claudeReq := convertOpenAIBody(t, `{"model":"claude-sonnet-4-20250514","messages":[`+
		`{"role":"user","content":"weather?"},`+
		`{"role":"assistant","tool_calls":[`+
		`{"id":"call_1","type":"function","function":{"name":"weather","arguments":"{}"}}]},`+
		`{"role":"tool","tool_call_id":"call_1","content":"sunny"},`+
		`{"role":"assistant","content":"It is sunny."},`+
		`{"role":"user","content":"and tomorrow?"},`+
		`{"role":"assistant","tool_calls":[`+
		`{"id":"call_2","type":"function","function":{"name":"weather","arguments":"{}"}}]},`+
		`{"role":"tool","tool_call_id":"call_2","content":"rain"}]}`)

	// A result is only grouped with results of the same assistant turn.
	require.Len(t, claudeReq.Messages, 7)
	assert.Equal(t, "call_1", claudeReq.Messages[2].Content[0].ToolUseID)
	assert.Len(t, claudeReq.Messages[2].Content, 1)
	assert.Equal(t, "call_2", claudeReq.Messages[6].Content[0].ToolUseID)
	assert.Len(t, claudeReq.Messages[6].Content, 1)
}
