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

type openAIStreamHandler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)

// openAIStreamHandlers holds the handlers of an OpenAI API upstream for every
// client format its stream is served to.
var openAIStreamHandlers = []struct {
	name    string
	handler openAIStreamHandler
	mode    mode.Mode
	path    string
}{
	{
		name: "openai",
		handler: func(mt *meta.Meta, c *gin.Context, resp *http.Response) (adaptor.DoResponseResult, adaptor.Error) {
			_, err := openai.StreamHandler(mt, c, resp, nil)

			return adaptor.DoResponseResult{}, err
		},
		mode: mode.ChatCompletions,
		path: "/v1/chat/completions",
	},
	{
		name:    "claude",
		handler: openai.ClaudeStreamHandler,
		mode:    mode.Anthropic,
		path:    "/v1/messages",
	},
	{
		name:    "gemini",
		handler: openai.GeminiStreamHandler,
		mode:    mode.Gemini,
		path:    "/v1beta/models/gpt-4o:streamGenerateContent",
	},
}

// runStream answers like an upstream that sends the body and ends the response.
func runStream(
	t *testing.T,
	h openAIStreamHandler,
	m mode.Mode,
	path, body string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	_, err := h(&meta.Meta{Mode: m, OriginModel: "gpt-4o", ActualModel: "gpt-4o"}, c, resp)

	return w, err
}

// streamBody names the body of an upstream answer.
type streamBody struct {
	name string
	body string
}

// streamsWithoutEvent holds the answers of upstreams that end a stream
// without a single event.
var streamsWithoutEvent = []streamBody{
	{name: "empty body", body: ""},
	{name: "comment only", body: ": ping\n\n"},
	{name: "done only", body: "data: [DONE]\n\n"},
	{
		name: "error without data prefix",
		body: `{"error":{"message":"bad","type":"invalid_request_error","code":"x"}}`,
	},
}

func TestStreamHandlersReturnErrorForStreamWithoutEvent(t *testing.T) {
	for _, h := range openAIStreamHandlers {
		for _, tc := range streamsWithoutEvent {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				w, err := runStream(t, h.handler, h.mode, h.path, tc.body)
				require.NotNil(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())
				assert.Contains(
					t,
					string(must(err.MarshalJSON())),
					"upstream returned an empty stream",
				)

				// Nothing was sent, so the relay can retry the request.
				assert.Empty(t, w.Body.String())
			})
		}
	}
}

func TestResponsesStreamHandlersReturnErrorForStreamWithoutEvent(t *testing.T) {
	// A Responses API stream has no done marker, so that case is left out.
	cases := []streamBody{streamsWithoutEvent[0], streamsWithoutEvent[1], streamsWithoutEvent[3]}

	for _, h := range responsesStreamHandlers {
		for _, tc := range cases {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				w, _, err := runResponsesStream(t, h.handler, h.mode, h.path, tc.body, nil, 0)
				require.NotNil(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())
				assert.Contains(
					t,
					string(must(err.MarshalJSON())),
					"upstream returned an empty stream",
				)
				assert.Empty(t, w.Body.String())
			})
		}
	}
}

func TestResponsesStreamHandlersEndStreamWithoutResponse(t *testing.T) {
	// A stream that reports its response only in the event that ends it still
	// ends as an answer.
	for _, h := range responsesStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, _, err := runResponsesStream(
				t,
				h.handler,
				h.mode,
				h.path,
				responsesStreamCompletedEvent,
				nil,
				0,
			)
			require.Nil(t, err)
			assert.Contains(t, w.Body.String(), h.ended)
		})
	}
}

// streamsWithoutType holds the data events of a stream that name no type.
var streamsWithoutType = []streamBody{
	{name: "object without type", body: "data: {\"delta\":\"x\"}\n\n"},
	{name: "empty object", body: "data: {}\n\n"},
	{name: "null type", body: "data: {\"type\":null,\"x\":1}\n\n"},
	{name: "not JSON", body: "data: ping\n\n"},
}

func TestResponsesStreamHandlerLeavesOutEventWithoutType(t *testing.T) {
	// The handler of a Responses API stream forwards the events as it receives
	// them, with the event name taken from their type.
	native := responsesStreamHandlers[0]

	for _, tc := range streamsWithoutType {
		t.Run(tc.name, func(t *testing.T) {
			// Writing the event as it is would fail and end the stream: it is
			// left out, and the events after it still reach the client.
			w, _, err := runResponsesStream(
				t,
				native.handler,
				native.mode,
				native.path,
				responsesStreamPartial+tc.body+responsesStreamCompletedEvent,
				nil,
				0,
			)
			require.Nil(t, err)

			body := w.Body.String()

			assert.Equal(t, 4, strings.Count(body, "event: "))
			assert.Contains(t, body, "event: response.completed")

			// A stream made of such events alone is a stream without event.
			w, _, err = runResponsesStream(
				t,
				native.handler,
				native.mode,
				native.path,
				tc.body+tc.body,
				nil,
				0,
			)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())
			assert.Empty(t, w.Body.String())
		})
	}
}
