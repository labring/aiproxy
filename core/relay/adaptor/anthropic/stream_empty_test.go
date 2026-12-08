package anthropic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// claudeUpstreamStreamHandlers holds the handlers of a Claude API upstream for
// every client format its stream is served to.
var claudeUpstreamStreamHandlers = []struct {
	name    string
	handler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)
	mode    mode.Mode
	// errorBody is the error the client format receives for a stream without event.
	errorBody string
}{
	{
		name:      "claude",
		handler:   anthropic.StreamHandler,
		mode:      mode.Anthropic,
		errorBody: `{"type":"error","error":{"type":"upstream_error","message":"upstream returned an empty stream"}}`,
	},
	{
		name:      "openai",
		handler:   anthropic.OpenAIStreamHandler,
		mode:      mode.ChatCompletions,
		errorBody: `{"error":{"message":"upstream returned an empty stream","type":"upstream_error"}}`,
	},
	{
		name:      "gemini",
		handler:   anthropic.GeminiStreamHandler,
		mode:      mode.Gemini,
		errorBody: `{"error":{"code":502,"message":"upstream returned an empty stream","status":"upstream_error"}}`,
	},
}

// runClaudeStream answers like an upstream that sends the body and ends the
// response.
func runClaudeStream(
	t *testing.T,
	handler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error),
	m mode.Mode,
	body string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	_, err := handler(
		&meta.Meta{Mode: m, OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)

	return recorder, err
}

// claudeStreamsWithoutEvent holds the answers of upstreams that end a stream
// without a single event.
var claudeStreamsWithoutEvent = []struct {
	name string
	body string
}{
	{name: "empty body", body: ""},
	{name: "comment only", body: ": ping\n\n"},
	{name: "done only", body: "data: [DONE]\n\n"},
	{
		name: "error without data prefix",
		body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
	},
}

func TestClaudeStreamHandlersReturnErrorForStreamWithoutEvent(t *testing.T) {
	for _, h := range claudeUpstreamStreamHandlers {
		for _, tc := range claudeStreamsWithoutEvent {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				recorder, err := runClaudeStream(t, h.handler, h.mode, tc.body)
				require.Error(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())

				// The error is reported in the format of the request.
				body, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, h.errorBody, string(body))

				// Nothing was sent, so the relay can retry the request.
				assert.Empty(t, recorder.Body.String())
			})
		}
	}
}
