package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	streamCutChunk  = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"Hel"},"finish_reason":null}]}`
	streamStopChunk = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"Hel"},"finish_reason":"stop"}]}`
)

func runOpenAIChatStream(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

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

	_, err := openai.StreamHandler(
		&meta.Meta{
			Mode:        mode.ChatCompletions,
			OriginModel: "gpt-4o",
			ActualModel: "gpt-4o",
		},
		c,
		resp,
		nil,
	)
	require.Nil(t, err)

	return w
}

func TestStreamHandlerCutBeforeDoneWithoutFinishReason(t *testing.T) {
	w := runOpenAIChatStream(t, streamCutChunk+"\n\n")

	out := w.Body.String()
	assert.Contains(t, out, "Hel")
	assert.Contains(t, out, "before [DONE]")
	assert.NotContains(t, out, "data: [DONE]")
}

func TestStreamHandlerFinishReasonWithoutDone(t *testing.T) {
	w := runOpenAIChatStream(t, streamStopChunk+"\n\n")

	out := w.Body.String()
	assert.Contains(t, out, "Hel")
	assert.Contains(t, out, "data: [DONE]")
	assert.NotContains(t, out, "before [DONE]")
}

func TestStreamHandlerDoneWithoutFinishReason(t *testing.T) {
	w := runOpenAIChatStream(t, streamCutChunk+"\n\ndata: [DONE]\n\n")

	out := w.Body.String()
	assert.Contains(t, out, "Hel")
	assert.Contains(t, out, "data: [DONE]")
	assert.NotContains(t, out, "before [DONE]")
}
