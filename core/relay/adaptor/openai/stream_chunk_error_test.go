package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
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

const (
	streamPartialChunk = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"partial"},"finish_reason":null}]}`
	streamErrorChunk   = `data: {"error":{"message":"upstream overloaded","type":"server_error","code":"server_error"}}`
	streamErrorFinish  = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"error"}]}`
)

func runChatStreamConversion(
	t *testing.T,
	m mode.Mode,
	path string,
	lines ...string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	body := strings.Join(append(lines, "", "data: [DONE]", ""), "\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	mt := &meta.Meta{Mode: m, OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	var err adaptor.Error
	if m == mode.Anthropic {
		_, err = openai.ClaudeStreamHandler(mt, c, resp)
	} else {
		_, err = openai.GeminiStreamHandler(mt, c, resp)
	}

	return w, err
}

func TestClaudeStreamHandlerForwardsMidStreamError(t *testing.T) {
	for name, errLine := range map[string]string{
		"error object":        streamErrorChunk,
		"error finish reason": streamErrorFinish,
	} {
		t.Run(name, func(t *testing.T) {
			w, err := runChatStreamConversion(
				t, mode.Anthropic, "/v1/messages", streamPartialChunk, errLine,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "partial")
			assert.Contains(t, out, "event: error")
			assert.NotContains(t, out, "message_stop")
			assert.NotContains(t, out, `"stop_reason":"error"`)
			assert.NotContains(t, out, "end_turn")
		})
	}
}

func TestClaudeStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	w, err := runChatStreamConversion(t, mode.Anthropic, "/v1/messages", streamErrorChunk)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Empty(t, w.Body.String())
}

func TestGeminiStreamHandlerForwardsMidStreamError(t *testing.T) {
	w, err := runChatStreamConversion(
		t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent",
		streamPartialChunk, streamErrorChunk,
	)
	require.Nil(t, err)

	out := w.Body.String()
	assert.Contains(t, out, "partial")
	assert.Contains(t, out, "upstream overloaded")
}

func TestGeminiStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	w, err := runChatStreamConversion(
		t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent", streamErrorChunk,
	)
	require.NotNil(t, err)
	assert.Contains(t, string(must(err.MarshalJSON())), "upstream overloaded")
	assert.Empty(t, w.Body.String())
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}

	return b
}
