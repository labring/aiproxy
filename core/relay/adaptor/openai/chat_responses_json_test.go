package openai_test

import (
	"io"
	"testing"

	"github.com/labring/aiproxy/core/internal/testutil"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestConvertChatCompletionToResponsesRequestJSONStability(t *testing.T) {
	convert := func(channel *model.Channel, request string) func() ([]byte, error) {
		return func() ([]byte, error) {
			m := meta.NewMeta(channel, mode.ChatCompletions, "example-model", model.ModelConfig{})

			result, err := openai.ConvertChatCompletionToResponsesRequest(
				m,
				testutil.NewJSONRequest(t, "/v1/chat/completions", request),
			)
			if err != nil {
				return nil, err
			}

			return io.ReadAll(result.Body)
		}
	}

	t.Run("tool schemas", func(t *testing.T) {
		first := testutil.RequireStableRequestJSON(
			t,
			convert(&model.Channel{Type: model.ChannelTypeOpenAI}, testutil.OpenAIToolRequestJSON),
		)
		require.Contains(t, first, `"metadata":{"tags":{"x":1,"y":2},"user_id":"u1"}`)
		require.Contains(
			t,
			first,
			`"parameters":{`+testutil.StableToolSchema+`,"required":["zone"],"type":"object"}`,
		)
	})

	t.Run("structured output schema", func(t *testing.T) {
		const request = `{
			"model":"example-model",
			"messages":[{"role":"user","content":"hello"}],
			"response_format":{"type":"json_schema","json_schema":{"name":"out","strict":true,"schema":{
				"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"},"c":{"type":"string"}},"required":["a","b","c"]}}}
		}`

		first := testutil.RequireStableRequestJSON(
			t,
			convert(&model.Channel{Type: model.ChannelTypeOpenAI}, request),
		)
		require.Contains(
			t,
			first,
			`"schema":{"properties":{"a":{"type":"string"},"b":{"type":"string"},"c":{"type":"string"}},"required":["a","b","c"],"type":"object"}`,
		)
	})

	t.Run("tool result as text parts", func(t *testing.T) {
		const request = `{
			"model":"example-model",
			"messages":[
				{"role":"user","content":"Look up a place."},
				{"role":"assistant","content":null,"tool_calls":[{"id":"call_example","type":"function","function":{"name":"lookup","arguments":"{}"}}]},
				{"role":"tool","tool_call_id":"call_example","content":[{"type":"text","text":"Found it."},{"type":"text","text":"Rank 3."}]}
			]
		}`

		first := testutil.RequireStableRequestJSON(
			t,
			convert(&model.Channel{Type: model.ChannelTypeOpenAI}, request),
		)
		require.Contains(
			t,
			first,
			`"output":"[{\"text\":\"Found it.\",\"type\":\"text\"},{\"text\":\"Rank 3.\",\"type\":\"text\"}]"`,
		)
	})
}
