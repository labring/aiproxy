package anthropic_test

import (
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A tool without parameters streams no argument fragment, or only empty ones,
// but OpenAI clients parse the accumulated arguments as JSON.
func TestOpenAIStreamHandlerToolCallArguments(t *testing.T) {
	const (
		start = `data: {"type":"content_block_start","index":%INDEX%,"content_block":{"type":"tool_use","id":"toolu_%INDEX%","name":"now","input":{}}}` + "\n\n"
		delta = `data: {"type":"content_block_delta","index":%INDEX%,"delta":{"type":"input_json_delta","partial_json":%PART%}}` + "\n\n"
		stop  = `data: {"type":"content_block_stop","index":%INDEX%}` + "\n\n"
	)

	block := func(index string, parts ...string) string {
		events := start
		for _, part := range parts {
			events += strings.ReplaceAll(delta, "%PART%", part)
		}

		return strings.ReplaceAll(events+stop, "%INDEX%", index)
	}

	textBlock := `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		`data: {"type":"content_block_stop","index":0}` + "\n\n"

	for _, tc := range []struct {
		name string
		body string
		want []string
	}{
		{name: "no delta", body: block("0"), want: []string{"{}"}},
		{name: "empty delta", body: block("0", `""`), want: []string{"{}"}},
		{
			name: "arguments",
			body: block("0", `""`, `"{\"a\":"`, `"1}"`),
			want: []string{`{"a":1}`},
		},
		{
			name: "after a text block, next to a call with arguments",
			body: textBlock + block("1", `""`) + block("2", `"{\"a\":1}"`),
			want: []string{"{}", `{"a":1}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder, err := runClaudeStream(
				t,
				anthropic.OpenAIStreamHandler,
				mode.ChatCompletions,
				tc.body+
					`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}`+"\n\n"+
					`data: {"type":"message_stop"}`+"\n\n",
			)
			require.Nil(t, err)

			arguments := make([]string, len(tc.want))

			for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
				data, ok := strings.CutPrefix(line, "data: ")
				if !ok || data == "[DONE]" {
					continue
				}

				var chunk relaymodel.ChatCompletionsStreamResponse
				require.NoError(t, sonic.UnmarshalString(data, &chunk))

				for _, choice := range chunk.Choices {
					for _, call := range choice.Delta.ToolCalls {
						require.Less(t, call.Index, len(arguments))
						arguments[call.Index] += call.Function.Arguments
					}
				}
			}

			assert.Equal(t, tc.want, arguments)
		})
	}
}
