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

type responsesStreamHandler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)

// responsesStreamLifecycle holds the events a Responses API stream sends before
// its first piece of output.
const responsesStreamLifecycle = "event: response.created\n" +
	`data: {"type":"response.created","response":{"id":"resp_1","object":"response","created_at":1,"status":"in_progress","model":"gpt-5.1","output":[],"store":false}}` +
	"\n\n"

// responsesStreamPartial holds a Responses API stream up to its first piece of output.
const responsesStreamPartial = responsesStreamLifecycle +
	"event: response.output_item.added\n" +
	`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}` +
	"\n\n" +
	"event: response.output_text.delta\n" +
	`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"partial"}` +
	"\n\n"

// responsesStreamCompleted holds a Responses API stream that ends normally.
const responsesStreamCompleted = responsesStreamPartial +
	"event: response.completed\n" +
	`data: {"type":"response.completed","response":{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5.1","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"partial"}]}],"store":false,"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}}` +
	"\n\n"

var responsesStreamHandlers = []struct {
	name    string
	handler responsesStreamHandler
	mode    mode.Mode
	path    string
	// ended marks the last piece a client format sends for a complete answer.
	ended string
}{
	{
		name: "responses",
		handler: func(m *meta.Meta, c *gin.Context, resp *http.Response) (adaptor.DoResponseResult, adaptor.Error) {
			return openai.ResponseStreamHandler(m, nil, c, resp)
		},
		mode:  mode.Responses,
		path:  "/v1/responses",
		ended: "response.completed",
	},
	{
		name:    "chat",
		handler: openai.ConvertResponsesToChatCompletionStreamResponse,
		mode:    mode.ChatCompletions,
		path:    "/v1/chat/completions",
		ended:   "data: [DONE]",
	},
	{
		name:    "claude",
		handler: openai.ConvertResponsesToClaudeStreamResponse,
		mode:    mode.Anthropic,
		path:    "/v1/messages",
		ended:   "event: message_stop",
	},
	{
		name:    "gemini",
		handler: openai.ConvertResponsesToGeminiStreamResponse,
		mode:    mode.Gemini,
		path:    "/v1beta/models/gpt-5.1:streamGenerateContent",
		ended:   "finishReason",
	},
}

// runResponsesStreamWithReadError answers like an upstream whose connection
// drops after the given part of the stream.
func runResponsesStreamWithReadError(
	t *testing.T,
	h responsesStreamHandler,
	m mode.Mode,
	path, prefix string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body: io.NopCloser(&failingStreamReader{
			prefix: strings.NewReader(prefix),
			err:    io.ErrUnexpectedEOF,
		}),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	_, err := h(&meta.Meta{Mode: m, OriginModel: "gpt-5.1", ActualModel: "gpt-5.1"}, c, resp)

	return w, err
}

func TestResponsesStreamHandlersReturnReadErrorBeforeOutput(t *testing.T) {
	for _, h := range responsesStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, err := runResponsesStreamWithReadError(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamLifecycle,
			)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())
			assert.Contains(t, string(must(err.MarshalJSON())), io.ErrUnexpectedEOF.Error())
			assert.Empty(t, w.Body.String())
		})
	}
}

func TestResponsesStreamHandlersForwardReadErrorAfterOutput(t *testing.T) {
	for _, h := range responsesStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, err := runResponsesStreamWithReadError(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamPartial,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "partial")
			assert.Contains(t, out, `"error"`)
			assert.Contains(t, out, io.ErrUnexpectedEOF.Error())
			assert.NotContains(t, out, h.ended)
		})
	}

	t.Run("responses error event", func(t *testing.T) {
		h := responsesStreamHandlers[0]

		w, err := runResponsesStreamWithReadError(
			t,
			h.handler,
			h.mode,
			h.path,
			responsesStreamPartial,
		)
		require.Nil(t, err)

		// The error event carries the error at the top level, the way the API sends it.
		assert.Contains(
			t,
			w.Body.String(),
			"event: error\ndata: {\"type\":\"error\",\"code\":\"bad_response\",\"message\":\"unexpected EOF\",\"param\":null,\"sequence_number\":1}",
		)
	})
}

func TestResponsesStreamHandlersIgnoreReadErrorAfterCompleted(t *testing.T) {
	for _, h := range responsesStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, err := runResponsesStreamWithReadError(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamCompleted,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, h.ended)
			assert.NotContains(t, out, io.ErrUnexpectedEOF.Error())
		})
	}
}
