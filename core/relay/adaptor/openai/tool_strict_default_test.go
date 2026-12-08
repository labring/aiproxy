package openai_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertToolsToResponseTools_StrictDefault(t *testing.T) {
	tools := []relaymodel.Tool{
		{
			Type: relaymodel.ToolChoiceTypeFunction,
			Function: relaymodel.Function{
				Name:        "get_weather",
				Description: "Get weather",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"city": map[string]any{"type": "string"},
					},
				},
			},
		},
		{
			Type: relaymodel.ToolChoiceTypeFunction,
			Function: relaymodel.Function{
				Name:   "strict_fn",
				Strict: new(true),
			},
		},
		{
			Type:   relaymodel.ToolChoiceTypeFunction,
			Name:   "explicit_false_fn",
			Strict: new(false),
		},
		{
			Type: "web_search",
		},
	}

	got := openai.ConvertToolsToResponseTools(tools)
	require.Len(t, got, 4)

	// Function tool without strict defaults to false
	require.NotNil(t, got[0].Strict)
	assert.False(t, *got[0].Strict)

	raw0, err := json.Marshal(got[0])
	require.NoError(t, err)

	var m0 map[string]any
	require.NoError(t, json.Unmarshal(raw0, &m0))
	strictVal, hasStrict := m0["strict"]
	assert.True(t, hasStrict, "expected strict field in JSON for function tool")
	assert.Equal(t, false, strictVal)

	// Explicit strict: true is preserved
	require.NotNil(t, got[1].Strict)
	assert.True(t, *got[1].Strict)

	// Explicit strict: false is preserved
	require.NotNil(t, got[2].Strict)
	assert.False(t, *got[2].Strict)

	// Non-function tool does not get strict set
	assert.Nil(t, got[3].Strict)
	raw3, err := json.Marshal(got[3])
	require.NoError(t, err)

	var m3 map[string]any
	require.NoError(t, json.Unmarshal(raw3, &m3))
	_, hasStrict3 := m3["strict"]
	assert.False(t, hasStrict3, "non-function tool should not include strict")
}

func TestConvertChatToResponsesRequest_LegacyFunctionsStrictDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := map[string]any{
		"model": "gpt-4o",
		"messages": []map[string]any{
			{"role": "user", "content": "hi"},
		},
		"functions": []map[string]any{
			{
				"name":        "legacy_fn",
				"description": "Legacy function",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"x": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	reqBytes, err := json.Marshal(body)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(
		t.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(reqBytes),
	)
	req.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{ActualModel: "gpt-4o"}
	result, err := openai.ConvertChatCompletionToResponsesRequest(m, req)
	require.NoError(t, err)

	outBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var respReq struct {
		Tools []map[string]any `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(outBytes, &respReq))
	require.Len(t, respReq.Tools, 1)
	assert.Equal(t, "function", respReq.Tools[0]["type"])
	strictVal, hasStrict := respReq.Tools[0]["strict"]
	assert.True(t, hasStrict, "legacy function tool should explicitly set strict")
	assert.Equal(t, false, strictVal)
}

func TestConvertClaudeToResponsesRequest_ToolsStrictDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := map[string]any{
		"model":      "claude-sonnet-4-5",
		"max_tokens": 100,
		"messages": []map[string]any{
			{"role": "user", "content": "hi"},
		},
		"tools": []map[string]any{
			{
				"name":        "search_docs",
				"description": "Search docs",
				"input_schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	reqBytes, err := json.Marshal(body)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader(reqBytes),
	)
	req.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{ActualModel: "claude-sonnet-4-5"}
	result, err := openai.ConvertClaudeToResponsesRequest(m, req)
	require.NoError(t, err)

	outBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var respReq struct {
		Tools []map[string]any `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(outBytes, &respReq))
	require.Len(t, respReq.Tools, 1)
	assert.Equal(t, "function", respReq.Tools[0]["type"])
	strictVal, hasStrict := respReq.Tools[0]["strict"]
	assert.True(t, hasStrict, "Claude function tool should explicitly set strict")
	assert.Equal(t, false, strictVal)
}

func TestConvertGeminiToResponsesRequest_ToolsStrictDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{"text": "hi"},
				},
			},
		},
		"tools": []map[string]any{
			{
				"functionDeclarations": []map[string]any{
					{
						"name":        "lookup",
						"description": "Lookup item",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"id": map[string]any{"type": "STRING"},
							},
						},
					},
				},
			},
		},
	}
	reqBytes, err := json.Marshal(body)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/gemini-2.5-pro:generateContent",
		bytes.NewReader(reqBytes),
	)
	req.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{ActualModel: "gemini-2.5-pro"}
	result, err := openai.ConvertGeminiToResponsesRequest(m, req)
	require.NoError(t, err)

	outBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var respReq struct {
		Tools []map[string]any `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(outBytes, &respReq))
	require.Len(t, respReq.Tools, 1)
	assert.Equal(t, "function", respReq.Tools[0]["type"])
	strictVal, hasStrict := respReq.Tools[0]["strict"]
	assert.True(t, hasStrict, "Gemini function tool should explicitly set strict")
	assert.Equal(t, false, strictVal)
}
