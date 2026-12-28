package openai_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/require"
)

func TestClaudeRequestJSONStability(t *testing.T) {
	const request = `{
		"max_tokens": 256,
		"messages": [
			{"role":"user","content":"Look up a place."},
			{"role":"assistant","content":[{"type":"tool_use","id":"tool_example","name":"lookup",
				"input":{"zone":"<north>&","area":{"west":2,"east":1}}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool_example","content":"Found it."}]}
		],
		"tools": [{"name":"lookup","input_schema":{"type":"object","properties":{
			"zone":{"type":"string","description":"<north>&"},
			"area":{"type":"object","properties":{"west":{"type":"number"},"east":{"type":"number"}}}
		}}}],
		"tool_choice":{"type":"tool","name":"lookup"}
	}`

	t.Run("Chat Completions", func(t *testing.T) {
		addMetadata := func(converted *relaymodel.GeneralOpenAIRequest) error {
			converted.Metadata = map[string]any{"zone": "<north>&", "area": "coast"}

			return nil
		}

		convert := func(m *meta.Meta, r *http.Request) (adaptor.ConvertResult, error) {
			return openai.ConvertClaudeRequest(m, r, addMetadata)
		}

		body := requireStableRequestJSON(t, "/v1/messages", request, convert)
		require.Contains(t, body, `"tool_choice":{"function":{"name":"lookup"},"type":"function"}`)
		require.Contains(t, body, `"metadata":{"area":"coast","zone":"<north>&"}`)
	})

	t.Run("Responses", func(t *testing.T) {
		body := requireStableRequestJSON(
			t,
			"/v1/messages",
			request,
			openai.ConvertClaudeToResponsesRequest,
		)
		require.Contains(t, body, `"tool_choice":{"name":"lookup","type":"function"}`)
	})
}

func TestGeminiRequestJSONStability(t *testing.T) {
	const request = `{
		"contents": [
			{"role":"user","parts":[{"text":"Look up a place."}]},
			{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"zone":"<north>&","area":{"west":2,"east":1}}}}]},
			{"role":"user","parts":[
				{"functionResponse":{"name":"lookup","response":{"zone":"<north>&","found":true}}},
				{"functionResponse":{"name":"other","id":"call_00000000000000000000000000000001","response":{"zone":"<north>&","found":false}}},
				{"functionResponse":{"name":"fallback","response":{"zone":"<north>&","found":false}}}
			]}
		],
		"tools":[{"functionDeclarations":[{"name":"lookup","parameters":{"type":"OBJECT","properties":{
			"zone":{"type":"STRING","description":"<north>&"},
			"area":{"type":"OBJECT","properties":{"west":{"type":"NUMBER"},"east":{"type":"NUMBER"}}}
		}}}]}],
		"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup"]}}
	}`

	t.Run("Chat Completions", func(t *testing.T) {
		convert := func(m *meta.Meta, r *http.Request) (adaptor.ConvertResult, error) {
			return openai.ConvertGeminiRequest(m, r)
		}

		body := requireStableRequestJSON(
			t,
			"/v1beta/models/example:generateContent",
			request,
			convert,
		)
		require.Contains(t, body, `"tool_choice":{"function":{"name":"lookup"},"type":"function"}`)
		require.Contains(t, body, `"content":"{\"found\":true,\"zone\":\"<north>&\"}"`)

		var converted relaymodel.GeneralOpenAIRequest

		require.NoError(t, json.Unmarshal([]byte(body), &converted))
		require.Len(t, converted.Messages, 7)

		ids := make(map[string]bool)

		for i := 1; i < len(converted.Messages); i += 2 {
			call, response := converted.Messages[i], converted.Messages[i+1]
			require.Len(t, call.ToolCalls, 1)
			id := call.ToolCalls[0].ID
			require.NotEmpty(t, id)
			require.False(t, ids[id], "tool call IDs must be unique within the request")
			ids[id] = true
			require.Equal(t, id, response.ToolCallID)
		}

		require.Equal(
			t,
			"call_00000000000000000000000000000001",
			converted.Messages[4].ToolCallID,
		)
	})

	t.Run("Responses", func(t *testing.T) {
		body := requireStableRequestJSON(
			t,
			"/v1beta/models/example:generateContent",
			request,
			openai.ConvertGeminiToResponsesRequest,
		)
		require.Contains(t, body, `"tool_choice":{"name":"lookup","type":"function"}`)
		require.Contains(t, body, `"output":"{\"found\":true,\"zone\":\"<north>&\"}"`)
	})
}

func requireStableRequestJSON(
	t *testing.T,
	path string,
	request string,
	convert func(*meta.Meta, *http.Request) (adaptor.ConvertResult, error),
) string {
	t.Helper()

	var first string

	for i := range 30 {
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			path,
			strings.NewReader(request),
		)
		req.Header.Set("Content-Type", "application/json")
		result, err := convert(&meta.Meta{ActualModel: "example"}, req)
		require.NoError(t, err)

		body, err := io.ReadAll(result.Body)
		require.NoError(t, err)

		if i == 0 {
			first = string(body)
		}

		require.Equal(t, first, string(body), "conversion %d", i+1)
	}

	require.Contains(
		t,
		first,
		`"properties":{"area":{"properties":{"east":{"type":"number"},"west":{"type":"number"}},"type":"object"},"zone":{"description":"<north>&","type":"string"}}`,
	)
	require.Contains(
		t,
		first,
		`"arguments":"{\"area\":{\"east\":1,\"west\":2},\"zone\":\"<north>&\"}"`,
	)

	return first
}
