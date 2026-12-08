package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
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

// responsesStreamOutput holds the output of a Responses API stream, without
// the events that carry the response.
const responsesStreamOutput = "event: response.output_item.added\n" +
	`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}` +
	"\n\n" +
	"event: response.output_text.delta\n" +
	`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"partial"}` +
	"\n\n"

// responsesStreamPartial holds a Responses API stream up to its first piece of output.
const responsesStreamPartial = responsesStreamLifecycle + responsesStreamOutput

// responsesStreamCompletedEvent holds the event that ends a Responses API
// stream normally.
const responsesStreamCompletedEvent = "event: response.completed\n" +
	`data: {"type":"response.completed","response":{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5.1","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"partial"}]}],"store":false,"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}}` +
	"\n\n"

// responsesStreamCompleted holds a Responses API stream that ends normally.
const responsesStreamCompleted = responsesStreamPartial + responsesStreamCompletedEvent

// responsesStreamFailed holds a Responses API stream that fails after its first
// piece of output without reporting usage.
const responsesStreamFailed = responsesStreamPartial +
	"event: response.failed\n" +
	`data: {"type":"response.failed","response":{"id":"resp_1","object":"response","created_at":1,"status":"failed","model":"gpt-5.1","output":[],"error":{"code":"server_error","message":"upstream failed"}}}` +
	"\n\n"

// responsesStreamErrored holds a Responses API stream that ends with the error
// event after its first piece of output.
const responsesStreamErrored = responsesStreamPartial +
	"event: error\n" +
	`data: {"type":"error","code":"server_error","message":"upstream failed","param":null,"sequence_number":4}` +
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

// runResponsesStream answers like an upstream that sends the body and then
// fails with readErr, when it is set. The request is counted as requestTokens
// input tokens.
func runResponsesStream(
	t *testing.T,
	h responsesStreamHandler,
	m mode.Mode,
	path, body string,
	readErr error,
	requestTokens int64,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var reader io.Reader = strings.NewReader(body)
	if readErr != nil {
		reader = &failingStreamReader{prefix: strings.NewReader(body), err: readErr}
	}

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(reader),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	result, err := h(&meta.Meta{
		Mode:         m,
		OriginModel:  "gpt-5.1",
		ActualModel:  "gpt-5.1",
		RequestUsage: model.Usage{InputTokens: model.ZeroNullInt64(requestTokens)},
	}, c, resp)

	return w, result, err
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

	w, _, err := runResponsesStream(t, h, m, path, prefix, io.ErrUnexpectedEOF, 0)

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

func TestResponsesStreamHandlersCountUsageOfFailedStream(t *testing.T) {
	const requestTokens = 11

	outputTokens := openai.CountTokenText("partial", "gpt-5.1")

	// assertCounted checks that the stream is counted from the request and the
	// output received.
	assertCounted := func(t *testing.T, result adaptor.DoResponseResult) {
		t.Helper()
		assert.False(t, result.AsyncUsage)
		assert.EqualValues(t, requestTokens, result.Usage.InputTokens)
		assert.EqualValues(t, outputTokens, result.Usage.OutputTokens)
		assert.EqualValues(t, requestTokens+outputTokens, result.Usage.TotalTokens)
	}

	for _, h := range responsesStreamHandlers {
		t.Run(h.name+" failed after output", func(t *testing.T) {
			w, result, err := runResponsesStream(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamFailed,
				nil,
				requestTokens,
			)
			require.Nil(t, err)
			assert.Contains(t, w.Body.String(), "partial")

			// The upstream reported no usage and none is fetched for the
			// stream later.
			assertCounted(t, result)
		})
	}

	// The Claude conversion sends message_start for response.created, so a
	// stream without it writes nothing and returns the read error to retry.
	for _, h := range responsesStreamHandlers {
		if h.name == "claude" {
			continue
		}

		t.Run(h.name+" cut after output without response", func(t *testing.T) {
			_, result, err := runResponsesStream(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamOutput,
				io.ErrUnexpectedEOF,
				requestTokens,
			)
			require.Nil(t, err)
			assertCounted(t, result)
		})
	}
}

func TestResponsesStreamHandlersFetchUsageOfCutStreamLater(t *testing.T) {
	const requestTokens = 11

	cases := []struct {
		name    string
		body    string
		readErr error
	}{
		{name: "cut after output", body: responsesStreamPartial, readErr: io.ErrUnexpectedEOF},
		{name: "error after output", body: responsesStreamErrored},
	}

	for _, h := range responsesStreamHandlers {
		for _, tc := range cases {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				_, result, err := runResponsesStream(
					t,
					h.handler,
					h.mode,
					h.path,
					tc.body,
					tc.readErr,
					requestTokens,
				)
				require.Nil(t, err)

				// The response is still in progress upstream: its usage is
				// fetched from there afterwards.
				assert.True(t, result.AsyncUsage)
				assert.Zero(t, result.Usage.TotalTokens)
			})
		}
	}
}

func TestResponsesStreamHandlersKeepUsageOfEndedStream(t *testing.T) {
	const requestTokens = 11

	for _, h := range responsesStreamHandlers {
		t.Run(h.name+" cut before output", func(t *testing.T) {
			_, result, err := runResponsesStream(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamLifecycle,
				io.ErrUnexpectedEOF,
				requestTokens,
			)
			require.NotNil(t, err)
			assert.Zero(t, result.Usage.TotalTokens)
		})

		t.Run(h.name+" completed with usage", func(t *testing.T) {
			_, result, err := runResponsesStream(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamCompleted,
				nil,
				requestTokens,
			)
			require.Nil(t, err)
			assert.EqualValues(t, 7, result.Usage.InputTokens)
			assert.EqualValues(t, 2, result.Usage.OutputTokens)
			assert.EqualValues(t, 9, result.Usage.TotalTokens)
		})
	}
}
