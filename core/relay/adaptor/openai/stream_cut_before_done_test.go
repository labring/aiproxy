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

func runOpenAIChatStream(t *testing.T, model, body string) *httptest.ResponseRecorder {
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
			OriginModel: model,
			ActualModel: model,
		},
		c,
		resp,
		nil,
	)
	require.Nil(t, err)

	return w
}

// A stream the upstream ended without [DONE] ends the same way for the
// client: [DONE] is not added, and neither is an error the upstream did not
// send.
func TestStreamHandlerEndsCutStreamAsUpstreamDid(t *testing.T) {
	w := runOpenAIChatStream(t, "gpt-4o", streamCutChunk+"\n\n")

	assert.Equal(t, streamCutChunk+"\n\n", w.Body.String())
}

// [DONE] is the end marker of the protocol, so a stream that stops after a
// finish_reason without it is ended the same way: as the upstream sent it.
func TestStreamHandlerFinishReasonWithoutDoneEndsAsUpstreamSent(t *testing.T) {
	w := runOpenAIChatStream(t, "gpt-4o", streamStopChunk+"\n\n")

	assert.Equal(t, streamStopChunk+"\n\n", w.Body.String())
}

func TestStreamHandlerDoneWithoutFinishReason(t *testing.T) {
	w := runOpenAIChatStream(t, "gpt-4o", streamCutChunk+"\n\ndata: [DONE]\n\n")

	out := w.Body.String()
	assert.Contains(t, out, streamCutChunk)
	assert.Contains(t, out, "data: [DONE]")
	assert.NotContains(t, out, `"error"`)
}

func TestStreamHandlerDoneAfterUsage(t *testing.T) {
	// include_usage puts usage on the final chunk, which carries no text: the
	// [DONE] after it still completes the stream.
	w := runOpenAIChatStream(
		t,
		"deepseek-chat",
		streamContentChunk+"\n\n"+streamUsageChunk+"\n\ndata: [DONE]\n\n",
	)

	out := w.Body.String()
	assert.Contains(t, out, streamUsageChunk)
	assert.Contains(t, out, "data: [DONE]")
	assert.NotContains(t, out, `"error"`)
}

func runOpenAIClaudeStream(t *testing.T, body string) *httptest.ResponseRecorder {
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
		"/v1/messages",
		nil,
	)

	_, err := openai.ClaudeStreamHandler(
		&meta.Meta{
			Mode:        mode.Anthropic,
			OriginModel: "claude-sonnet-4-5",
			ActualModel: "gpt-4o",
		},
		c,
		resp,
	)
	require.Nil(t, err)

	return w
}

func TestClaudeStreamHandlerCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: streamCutChunk + "\n\n"},
		{
			name:     "finish reason without done",
			stream:   streamStopChunk + "\n\n",
			complete: true,
		},
		{
			name:     "done without finish reason",
			stream:   streamCutChunk + "\n\ndata: [DONE]\n\n",
			complete: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := runOpenAIClaudeStream(t, tt.stream)
			out := w.Body.String()
			assert.Contains(t, out, "Hel")

			if tt.complete {
				assert.Contains(t, out, "message_stop")
				assert.NotContains(t, out, "upstream_error")
			} else {
				assert.NotContains(t, out, "message_stop")
				assert.Contains(t, out, "event: error")
				assert.Contains(t, out, "upstream_error")
			}
		})
	}
}

func runOpenAIGeminiStream(t *testing.T, body string) *httptest.ResponseRecorder {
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
		"/v1beta/models/gemini-2.5-flash:streamGenerateContent",
		nil,
	)

	_, err := openai.GeminiStreamHandler(
		&meta.Meta{
			Mode:        mode.Gemini,
			OriginModel: "gemini-2.5-flash",
			ActualModel: "gpt-4o",
		},
		c,
		resp,
	)
	require.Nil(t, err)

	return w
}

func TestGeminiStreamHandlerCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: streamCutChunk + "\n\n"},
		{
			name:     "finish reason without done",
			stream:   streamStopChunk + "\n\n",
			complete: true,
		},
		{
			name:     "done without finish reason",
			stream:   streamCutChunk + "\n\ndata: [DONE]\n\n",
			complete: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := runOpenAIGeminiStream(t, tt.stream)
			out := w.Body.String()
			assert.Contains(t, out, "Hel")

			if tt.complete {
				assert.NotContains(t, out, "upstream_error")
			} else {
				assert.Contains(t, out, "upstream_error")
			}
		})
	}
}
