package anthropic_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIConvertRequestToolMessageWithContentParts(t *testing.T) {
	// Image URLs stay URLs here so the test does not download anything.
	m := meta.NewMeta(
		&model.Channel{Configs: model.ChannelConfigs{"disable_auto_image_url_to_base64": true}},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{"model":"claude-sonnet-4-20250514","messages":[`+
			`{"role":"user","content":"take a screenshot"},`+
			`{"role":"assistant","tool_calls":[`+
			`{"id":"call_1","type":"function","function":{"name":"screenshot","arguments":"{}"}}]},`+
			`{"role":"tool","tool_call_id":"call_1","content":[`+
			`{"type":"text","text":"done"},`+
			`{"type":"image_url","image_url":{"url":"https://example.com/shot.png"}}]}]}`),
	)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.Messages, 3)

	// Claude accepts only user and assistant roles; a tool result is a
	// tool_result block in a user message, whatever shape its content has.
	result := claudeReq.Messages[2]
	assert.Equal(t, relaymodel.RoleUser, result.Role)
	require.Len(t, result.Content, 1)
	assert.Equal(t, relaymodel.ClaudeContentTypeToolResult, result.Content[0].Type)
	assert.Equal(t, "call_1", result.Content[0].ToolUseID)

	parts, ok := result.Content[0].Content.([]relaymodel.ClaudeContent)
	require.True(
		t,
		ok,
		"tool_result content should be a list of blocks, got %T",
		result.Content[0].Content,
	)
	require.Len(t, parts, 2)
	assert.Equal(t, relaymodel.ClaudeContentTypeText, parts[0].Type)
	assert.Equal(t, "done", parts[0].Text)
	assert.Equal(t, relaymodel.ClaudeContentTypeImage, parts[1].Type)
	require.NotNil(t, parts[1].Source)
	assert.Equal(t, "https://example.com/shot.png", parts[1].Source.URL)
}
