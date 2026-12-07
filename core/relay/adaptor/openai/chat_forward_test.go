package openai_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bodies carry spaces between their members so that a forwarded body can
// be told apart from a re-serialized one, which compacts them.
const chatResponseBody = `{"id": "chatcmpl-1", "object": "chat.completion", "created": 1741855028, "model": "deepseek-chat", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4}}`

func forwardChatResponse(
	t *testing.T,
	mt *meta.Meta,
	preHandler openai.PreHandler,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	result, err := openai.Handler(mt, c, resp, preHandler)
	require.Nil(t, err)

	return w, result
}

// decodeResponse decodes a JSON response body for value comparison.
func decodeResponse(t *testing.T, body string) map[string]any {
	t.Helper()

	var response map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &response))

	return response
}

// responseUsage returns the usage object of a response.
func responseUsage(t *testing.T, response map[string]any) map[string]any {
	t.Helper()

	usage, ok := response["usage"].(map[string]any)
	require.True(t, ok)

	return usage
}

// chatResponseMessage returns choices[0].message of a chat completion response.
func chatResponseMessage(t *testing.T, response map[string]any) map[string]any {
	t.Helper()

	choices, ok := response["choices"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, choices)

	message, ok := choices[0].(map[string]any)["message"].(map[string]any)
	require.True(t, ok)

	return message
}

func TestHandlerForwardsResponseWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	w, result := forwardChatResponse(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		nil,
		chatResponseBody,
	)

	assert.Equal(t, chatResponseBody, w.Body.String())
	assert.Equal(t, strconv.Itoa(len(chatResponseBody)), w.Header().Get("Content-Length"))
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
	assert.Equal(t, "chatcmpl-1", result.UpstreamID)
}

func TestHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w, _ := forwardChatResponse(t,
		&meta.Meta{OriginModel: "gpt-4o", ActualModel: "deepseek-chat"},
		nil,
		chatResponseBody,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "gpt-4o", response["model"])
	assert.Equal(t, "chatcmpl-1", response["id"])
	assert.Equal(t, "hi", chatResponseMessage(t, response)["content"])
	assert.NotContains(t, w.Body.String(), "deepseek-chat")
}

func TestHandlerAddsUsageWhenUpstreamOmitsIt(t *testing.T) {
	t.Parallel()

	body := `{"id": "chatcmpl-1", "object": "chat.completion", "model": "deepseek-chat", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}]}`

	w, result := forwardChatResponse(t,
		&meta.Meta{
			OriginModel:  "deepseek-chat",
			ActualModel:  "deepseek-chat",
			RequestUsage: model.Usage{InputTokens: 3},
		},
		nil,
		body,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "deepseek-chat", response["model"])
	assert.EqualValues(t, 3, responseUsage(t, response)["prompt_tokens"])
	assert.EqualValues(t, result.Usage.TotalTokens, responseUsage(t, response)["total_tokens"])
}

func TestHandlerForwardsResponseWhenPreHandlerReportsNoChange(t *testing.T) {
	t.Parallel()

	w, _ := forwardChatResponse(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		openai.ReasoningToReasoningContentPreHandler,
		chatResponseBody,
	)

	assert.Equal(t, chatResponseBody, w.Body.String())
}

func TestHandlerReserializesResponseWhenPreHandlerReportsChange(t *testing.T) {
	t.Parallel()

	body := `{"id": "chatcmpl-1", "object": "chat.completion", "model": "deepseek-chat", "choices": [{"index": 0, "message": {"role": "assistant", "reasoning": "hmm", "content": "hi"}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4}}`

	w, _ := forwardChatResponse(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		openai.ReasoningToReasoningContentPreHandler,
		body,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "deepseek-chat", response["model"])

	message := chatResponseMessage(t, response)
	assert.Equal(t, "hmm", message["reasoning_content"])
	assert.NotContains(t, message, "reasoning")
}

func TestHandlerRewritesNullModel(t *testing.T) {
	t.Parallel()

	const body = `{"id": "chatcmpl-1", "object": "chat.completion", "model": null, "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4}}`

	for name, origin := range map[string]string{"empty requested model": "", "requested model": "m"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w, _ := forwardChatResponse(
				t,
				&meta.Meta{OriginModel: origin, ActualModel: origin},
				nil,
				body,
			)

			response := decodeResponse(t, w.Body.String())
			assert.Equal(t, origin, response["model"])
		})
	}
}
