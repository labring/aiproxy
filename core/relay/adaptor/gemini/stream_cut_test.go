package gemini_test

import (
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamHandlerCleanEOF(t *testing.T) {
	const partial = `data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Hel"}]}}]}` +
		"\n\n"

	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: partial},
		{
			name: "finish reason",
			stream: partial + `data: {"candidates":[{"index":0,"finishReason":"STOP"}]}` +
				"\n\n",
			complete: true,
		},
		// finishReason is the end marker of a Gemini stream: a blocked
		// prompt after output or a [DONE] without it is a cut one.
		{
			name: "prompt blocked",
			stream: partial + `data: {"promptFeedback":{"blockReason":"SAFETY"}}` +
				"\n\n",
		},
		{name: "done without finish reason", stream: partial + "data: [DONE]\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder, err := runGeminiStream(
				t,
				gemini.StreamHandler,
				mode.ChatCompletions,
				tt.stream,
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "Hel")

			if tt.complete {
				assert.Contains(t, body, "[DONE]")
				assert.NotContains(t, body, "upstream_error")
			} else {
				assert.NotContains(t, body, "[DONE]")
				assert.Contains(t, body, "upstream_error")
			}
		})
	}
}

func TestClaudeStreamHandlerCleanEOF(t *testing.T) {
	const partial = `data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Hel"}]}}]}` +
		"\n\n"

	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: partial},
		{
			name: "finish reason",
			stream: partial + `data: {"candidates":[{"index":0,"finishReason":"STOP"}]}` +
				"\n\n",
			complete: true,
		},
		{
			name: "prompt blocked",
			stream: partial + `data: {"promptFeedback":{"blockReason":"SAFETY"}}` +
				"\n\n",
		},
		{name: "done without finish reason", stream: partial + "data: [DONE]\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder, err := runGeminiStream(
				t,
				gemini.ClaudeStreamHandler,
				mode.Anthropic,
				tt.stream,
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "Hel")

			if tt.complete {
				assert.Contains(t, body, "message_stop")
				assert.NotContains(t, body, "upstream_error")
			} else {
				assert.NotContains(t, body, "message_stop")
				assert.Contains(t, body, "event: error")
				assert.Contains(t, body, "upstream_error")
			}
		})
	}
}

func TestNativeStreamHandlerCleanEOF(t *testing.T) {
	const partial = `data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Hel"}]}}]}` +
		"\n\n"

	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: partial},
		{
			name: "finish reason",
			stream: partial + `data: {"candidates":[{"index":0,"finishReason":"STOP"}]}` +
				"\n\n",
			complete: true,
		},
		{
			name: "prompt blocked",
			stream: partial + `data: {"promptFeedback":{"blockReason":"SAFETY"}}` +
				"\n\n",
		},
		{name: "done without finish reason", stream: partial + "data: [DONE]\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder, err := runGeminiStream(
				t,
				gemini.NativeStreamHandler,
				mode.Gemini,
				tt.stream,
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "Hel")

			if tt.complete {
				assert.NotContains(t, body, "upstream_error")
			} else {
				assert.Contains(t, body, "upstream_error")
			}
		})
	}
}
