package gemini_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestPreservesAssistantTextWithToolCalls(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "user", "content": "What is the weather in Tokyo?"},
			{
				"role": "assistant",
				"content": "Let me check the weather in Tokyo.",
				"tool_calls": [
					{
						"id": "call_1",
						"type": "function",
						"function": {
							"name": "get_weather",
							"arguments": "{\"city\":\"Tokyo\"}"
						}
					}
				]
			},
			{"role": "tool", "tool_call_id": "call_1", "content": "{\"temp\":22}"}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.Len(t, converted.Contents, 3)

	assistantContent := converted.Contents[1]
	assert.Equal(t, relaymodel.GeminiRoleModel, assistantContent.Role)
	require.Len(t, assistantContent.Parts, 2)
	assert.Equal(t, "Let me check the weather in Tokyo.", assistantContent.Parts[0].Text)
	require.NotNil(t, assistantContent.Parts[1].FunctionCall)
	assert.Equal(t, "get_weather", assistantContent.Parts[1].FunctionCall.Name)
	assert.Equal(t, map[string]any{"city": "Tokyo"}, assistantContent.Parts[1].FunctionCall.Args)
}

func TestConvertRequestPreservesAssistantContentArrayWithToolCalls(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "user", "content": "Check status."},
			{
				"role": "assistant",
				"content": [{"type": "text", "text": "Checking status now."}],
				"tool_calls": [
					{
						"id": "call_2",
						"type": "function",
						"function": {
							"name": "check_status",
							"arguments": "{}"
						}
					}
				]
			}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.Len(t, converted.Contents, 2)

	assistantContent := converted.Contents[1]
	assert.Equal(t, relaymodel.GeminiRoleModel, assistantContent.Role)
	require.Len(t, assistantContent.Parts, 2)
	assert.Equal(t, "Checking status now.", assistantContent.Parts[0].Text)
	require.NotNil(t, assistantContent.Parts[1].FunctionCall)
	assert.Equal(t, "check_status", assistantContent.Parts[1].FunctionCall.Name)
}

func TestConvertRequestAssistantToolCallsWithoutText(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "user", "content": "Check status."},
			{
				"role": "assistant",
				"content": null,
				"tool_calls": [
					{
						"id": "call_3",
						"type": "function",
						"function": {
							"name": "check_status",
							"arguments": "{}"
						}
					}
				]
			}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.Len(t, converted.Contents, 2)

	assistantContent := converted.Contents[1]
	assert.Equal(t, relaymodel.GeminiRoleModel, assistantContent.Role)
	require.Len(t, assistantContent.Parts, 1)
	require.NotNil(t, assistantContent.Parts[0].FunctionCall)
	assert.Equal(t, "check_status", assistantContent.Parts[0].FunctionCall.Name)
}

func TestConvertClaudeRequestPreservesAssistantTextWithToolUse(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Anthropic,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"max_tokens": 1024,
		"messages": [
			{"role": "user", "content": "What is the weather in Tokyo?"},
			{
				"role": "assistant",
				"content": [
					{"type": "text", "text": "Let me look that up."},
					{"type": "tool_use", "id": "toolu_1", "name": "get_weather", "input": {"city": "Tokyo"}}
				]
			},
			{
				"role": "user",
				"content": [
					{"type": "tool_result", "tool_use_id": "toolu_1", "content": "22C"}
				]
			}
		]
	}`),
	)

	result, err := gemini.ConvertClaudeRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.Len(t, converted.Contents, 3)

	assistantContent := converted.Contents[1]
	assert.Equal(t, relaymodel.GeminiRoleModel, assistantContent.Role)
	require.Len(t, assistantContent.Parts, 2)
	assert.Equal(t, "Let me look that up.", assistantContent.Parts[0].Text)
	require.NotNil(t, assistantContent.Parts[1].FunctionCall)
	assert.Equal(t, "get_weather", assistantContent.Parts[1].FunctionCall.Name)
	assert.Equal(t, map[string]any{"city": "Tokyo"}, assistantContent.Parts[1].FunctionCall.Args)
}
