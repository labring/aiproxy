package anthropic_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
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

func TestOpenAIConvertRequestToolMessageEmptyContentParts(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "empty array",
			body: `{"model":"claude-sonnet-4-20250514","messages":[` +
				`{"role":"tool","tool_call_id":"call_1","content":[]}]}`,
		},
		{
			name: "null content",
			body: `{"model":"claude-sonnet-4-20250514","messages":[` +
				`{"role":"tool","tool_call_id":"call_1","content":null}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(tc.body),
			)

			claudeReq, err := anthropic.OpenAIConvertRequest(
				&meta.Meta{
					ActualModel: "claude-sonnet-4-20250514",
					OriginModel: "claude-sonnet-4-20250514",
					Mode:        mode.ChatCompletions,
				},
				req,
			)
			require.NoError(t, err)
			require.Len(t, claudeReq.Messages, 1)
			assert.Equal(t, relaymodel.RoleUser, claudeReq.Messages[0].Role)
			require.Len(t, claudeReq.Messages[0].Content, 1)
			assert.Equal(
				t,
				relaymodel.ClaudeContentTypeToolResult,
				claudeReq.Messages[0].Content[0].Type,
			)
			assert.Equal(t, "call_1", claudeReq.Messages[0].Content[0].ToolUseID)
			assert.Nil(t, claudeReq.Messages[0].Content[0].Content)

			encoded, err := sonic.Marshal(claudeReq)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), `"content":null`)
			assert.Contains(t, string(encoded), `{"type":"tool_result","tool_use_id":"call_1"}`)
		})
	}
}

func TestOpenAIConvertRequestToolMessageImageURLToBase64AndGrouping(t *testing.T) {
	pngBytes, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
	)
	require.NoError(t, err)

	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer imgServer.Close()

	body := `{"model":"claude-sonnet-4-20250514","messages":[` +
		`{"role":"assistant","tool_calls":[` +
		`{"id":"call_1","type":"function","function":{"name":"ping","arguments":"{}"}},` +
		`{"id":"call_2","type":"function","function":{"name":"screenshot","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_1","content":"ok"},` +
		`{"role":"tool","tool_call_id":"call_2","content":[` +
		`{"type":"text","text":"done"},` +
		`{"type":"image_url","image_url":{"url":"` + imgServer.URL + `/shot.png"}}]}]}`

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)

	m := meta.NewMeta(
		&model.Channel{},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.Messages, 2)

	// Both results belong to the same assistant turn and merge into one user message.
	grouped := claudeReq.Messages[1]
	assert.Equal(t, relaymodel.RoleUser, grouped.Role)
	require.Len(t, grouped.Content, 2)
	assert.Equal(t, "call_1", grouped.Content[0].ToolUseID)
	assert.Equal(t, "ok", grouped.Content[0].Content)
	assert.Equal(t, "call_2", grouped.Content[1].ToolUseID)

	parts, ok := grouped.Content[1].Content.([]relaymodel.ClaudeContent)
	require.True(t, ok)
	require.Len(t, parts, 2)
	assert.Equal(t, relaymodel.ClaudeContentTypeText, parts[0].Type)
	assert.Equal(t, relaymodel.ClaudeContentTypeImage, parts[1].Type)
	require.NotNil(t, parts[1].Source)
	assert.Equal(t, relaymodel.ClaudeImageSourceTypeBase64, parts[1].Source.Type)
	assert.Equal(t, "image/png", parts[1].Source.MediaType)
	assert.Empty(t, parts[1].Source.URL)
	assert.NotEmpty(t, parts[1].Source.Data)
}
