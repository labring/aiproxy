package gemini_test

import (
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// geminiUpstreamStreamHandlers holds the handlers of a Gemini API upstream for
// every client format, with the error the client format receives for a stream
// without event.
var geminiUpstreamStreamHandlers = []struct {
	name      string
	handler   geminiStreamHandler
	mode      mode.Mode
	errorBody string
	// doneOnly tells whether the handler ends the stream on a done marker.
	doneOnly bool
}{
	{
		name:      "openai",
		handler:   gemini.StreamHandler,
		mode:      mode.ChatCompletions,
		errorBody: `{"error":{"message":"upstream returned an empty stream","type":"upstream_error"}}`,
		doneOnly:  true,
	},
	{
		name:      "claude",
		handler:   gemini.ClaudeStreamHandler,
		mode:      mode.Anthropic,
		errorBody: `{"type":"error","error":{"type":"upstream_error","message":"upstream returned an empty stream"}}`,
		doneOnly:  true,
	},
	{
		name:      "gemini",
		handler:   gemini.NativeStreamHandler,
		mode:      mode.Gemini,
		errorBody: `{"error":{"code":502,"message":"upstream returned an empty stream","status":"upstream_error"}}`,
	},
}

// geminiStreamsWithoutEvent holds the answers of upstreams that end a stream
// without a single event.
var geminiStreamsWithoutEvent = []struct {
	name string
	body string
}{
	{name: "empty body", body: ""},
	{name: "comment only", body: ": ping\n\n"},
	{
		name: "error without data prefix",
		body: `{"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}`,
	},
	{name: "done only", body: "data: [DONE]\n\n"},
}

func TestGeminiStreamHandlersReturnErrorForStreamWithoutEvent(t *testing.T) {
	for _, h := range geminiUpstreamStreamHandlers {
		// The native handler forwards a done marker as it is, while the
		// others end the stream on it.
		cases := geminiStreamsWithoutEvent[:3]
		if h.doneOnly {
			cases = geminiStreamsWithoutEvent
		}

		for _, tc := range cases {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				recorder, err := runGeminiStream(t, h.handler, h.mode, tc.body)

				var apiErr adaptor.Error

				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode())

				// The error is reported in the format of the request.
				body, marshalErr := apiErr.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, h.errorBody, string(body))

				// Nothing was sent, so the relay can retry the request.
				assert.Empty(t, recorder.Body.String())
			})
		}
	}
}
