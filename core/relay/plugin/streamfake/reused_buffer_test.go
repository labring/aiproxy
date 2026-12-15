//nolint:testpackage
package streamfake

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chatCompletionsStream relays the response with the chat completions
// handler, the way the relay does behind the plugin.
type chatCompletionsStream struct{}

func (chatCompletionsStream) DoResponse(
	m *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	return openai.StreamHandler(m, c, resp, nil)
}

// The handler reads the stream with a scanner and hands each chunk to the
// writer as a view of the buffer of that scanner, which the chunks that
// follow overwrite. The writer keeps parts of a chunk until the stream is
// over: what it kept of a tool call has to survive the arguments after it.
func TestFakeStreamKeepsWhatItTookFromTheChunks(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		model       = "deepseek-v4.1-flash"
		responseID  = "chatcmpl-54b46674"
		toolCallID  = "call_54b46674-5572-9596-adfc-5d188b2cb5c2"
		toolCallTyp = "function"
		toolName    = "dataset_search"
		reasoning   = "Need to search the knowledge base for the authorization boundary first, " +
			"then narrow it down."
	)

	var (
		stream    strings.Builder
		arguments string
	)

	chunk := func(delta, finishReason string) {
		stream.WriteString(
			`data: {"id":"` + responseID + `","object":"chat.completion.chunk","model":"` + model +
				`","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finishReason + `}]}` +
				"\n\n",
		)
	}

	chunk(`{"role":"assistant","content":"","reasoning_content":"`+reasoning+`"}`, "null")
	chunk(
		`{"tool_calls":[{"index":0,"id":"`+toolCallID+`","type":"`+toolCallTyp+
			`","function":{"name":"`+toolName+`","arguments":""}}]}`,
		"null",
	)

	// More than the buffer of the scanner holds, so the chunks overwrite the
	// ones they follow.
	for i := range 40 {
		piece := `{"query":["kbauth shared authorization boundary ` + strconv.Itoa(i) +
			`","kbauth 共享授权边界"],"top_k":20}`

		arguments += piece

		chunk(
			`{"tool_calls":[{"index":0,"function":{"arguments":`+strconv.Quote(piece)+`}}]}`,
			"null",
		)
	}

	chunk(`{}`, `"tool_calls"`)
	stream.WriteString(
		`data: {"id":"` + responseID + `","object":"chat.completion.chunk","model":"` + model +
			`","choices":[],"usage":{"prompt_tokens":131317,"completion_tokens":299,"total_tokens":131616}}` +
			"\n\n",
	)
	stream.WriteString("data: [DONE]\n\n")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, relayErr := (&StreamFake{}).handleFakeStreamResponse(
		&meta.Meta{Mode: mode.ChatCompletions, OriginModel: model, ActualModel: model},
		nil,
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(stream.String())),
		},
		chatCompletionsStream{},
	)
	require.Nil(t, relayErr)

	var response struct {
		ID     string `json:"id"`
		Object string `json:"object"`

		Choices []struct {
			Message struct {
				ReasoningContent string `json:"reasoning_content"`

				ToolCalls []struct {
					ID   string `json:"id"`
					Type string `json:"type"`

					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`

			FinishReason string `json:"finish_reason"`
		} `json:"choices"`

		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}

	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))

	assert.Equal(t, "chat.completion", response.Object)
	assert.Equal(t, responseID, response.ID)

	require.Len(t, response.Choices, 1)

	choice := response.Choices[0]

	assert.Equal(t, reasoning, choice.Message.ReasoningContent)
	assert.Equal(t, "tool_calls", choice.FinishReason)

	require.Len(t, choice.Message.ToolCalls, 1)

	toolCall := choice.Message.ToolCalls[0]

	assert.Equal(t, toolCallID, toolCall.ID)
	assert.Equal(t, toolCallTyp, toolCall.Type)
	assert.Equal(t, toolName, toolCall.Function.Name)
	assert.Equal(t, arguments, toolCall.Function.Arguments)

	assert.Equal(t, 131317, response.Usage.PromptTokens)
	assert.Equal(t, 299, response.Usage.CompletionTokens)
	assert.Equal(t, 131616, response.Usage.TotalTokens)
}
