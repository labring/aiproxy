package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Some OpenAI-compatible servers send every parallel tool call with index 0 and
// only the id tells them apart. The last event repeats the id and name of the
// second call, which continues it.
var repeatedToolIndexChunks = []string{
	`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"weather","arguments":"{\"city\":"}}]}}]}`,
	`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]}}]}`,
	`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_b","type":"function","function":{"name":"time","arguments":"{\"zone\":"}}]}}]}`,
	`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_b","type":"function","function":{"name":"time","arguments":"\"CET\"}"}}]}}]}`,
}

const toolCallsFinishChunk = `{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`

func TestClaudeStreamHandlerRepeatedToolCallIndex(t *testing.T) {
	var stream strings.Builder
	for _, chunk := range append(repeatedToolIndexChunks, toolCallsFinishChunk, "[DONE]") {
		stream.WriteString("data: " + chunk + "\n\n")
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	_, relayErr := openai.ClaudeStreamHandler(
		&meta.Meta{ActualModel: "test-model"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(stream.String())),
		},
	)
	require.Nil(t, relayErr)

	var ids []string

	arguments := map[int]string{}

	for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}

		var event relaymodel.ClaudeStreamResponse
		require.NoError(t, sonic.UnmarshalString(data, &event))

		if event.ContentBlock != nil {
			ids = append(ids, event.ContentBlock.ID)
		}

		if event.Delta != nil {
			arguments[event.Index] += event.Delta.PartialJSON
		}
	}

	assert.Equal(t, []string{"call_a", "call_b"}, ids)
	assert.JSONEq(t, `{"city":"Paris"}`, arguments[0])
	assert.JSONEq(t, `{"zone":"CET"}`, arguments[1])
}

func TestConvertOpenAIStreamToGeminiRepeatedToolCallIndex(t *testing.T) {
	state := openai.NewGeminiStreamState()

	var calls []*relaymodel.GeminiFunctionCall

	for _, data := range append(repeatedToolIndexChunks, toolCallsFinishChunk) {
		var chunk relaymodel.ChatCompletionsStreamResponse
		require.NoError(t, sonic.UnmarshalString(data, &chunk))

		resp := state.ConvertOpenAIStreamToGemini(&meta.Meta{}, &chunk)
		if resp == nil {
			continue
		}

		for _, candidate := range resp.Candidates {
			for _, part := range candidate.Content.Parts {
				calls = append(calls, part.FunctionCall)
			}
		}
	}

	require.Len(t, calls, 2)
	assert.Equal(t, "weather", calls[0].Name)
	assert.Equal(t, map[string]any{"city": "Paris"}, calls[0].Args)
	assert.Equal(t, "time", calls[1].Name)
	assert.Equal(t, map[string]any{"zone": "CET"}, calls[1].Args)
	assert.Empty(t, state.ToolCallBuffer)
}
