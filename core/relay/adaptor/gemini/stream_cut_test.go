package gemini_test

import (
	"strings"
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

// everyGeminiStreamHandler lists the three client formats a Gemini stream is
// delivered in, with what tells that a stream without output completed.
var everyGeminiStreamHandler = []struct {
	name          string
	handler       geminiStreamHandler
	mode          mode.Mode
	completeMarks []string
}{
	{
		name:          "openai",
		handler:       gemini.StreamHandler,
		mode:          mode.ChatCompletions,
		completeMarks: []string{"content_filter", "[DONE]"},
	},
	{
		name:          "claude",
		handler:       gemini.ClaudeStreamHandler,
		mode:          mode.Anthropic,
		completeMarks: []string{"refusal", "message_stop"},
	},
	{
		name:          "native",
		handler:       gemini.NativeStreamHandler,
		mode:          mode.Gemini,
		completeMarks: []string{"SAFETY"},
	},
}

// A prompt blocked before any output is answered in full by its first chunk:
// no finishReason follows it, so the stream is complete.
func TestStreamHandlersCompletePromptBlockedBeforeOutput(t *testing.T) {
	const blocked = `data: {"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":5,"totalTokenCount":5}}` +
		"\n\n"

	for _, h := range everyGeminiStreamHandler {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStream(t, h.handler, h.mode, blocked)
			require.NoError(t, err)

			body := recorder.Body.String()
			for _, mark := range h.completeMarks {
				require.Contains(t, body, mark)
			}

			require.NotContains(t, body, "upstream_error")
		})
	}
}

// An error the upstream sends mid-stream already ended the answer: the end of
// the stream after it must not report a second one.
func TestStreamHandlersReportStreamErrorOnceAfterOutput(t *testing.T) {
	for _, h := range everyGeminiStreamHandler {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStream(
				t, h.handler, h.mode, geminiStreamTextChunk+geminiStreamErrorChunk,
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			require.Contains(t, body, "Hello")
			require.Equal(t, 1, strings.Count(body, "The model is overloaded"))
			require.NotContains(t, body, "stream ended before finishReason")
		})
	}
}
