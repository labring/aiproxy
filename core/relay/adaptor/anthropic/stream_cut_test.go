package anthropic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIStreamHandlerCleanEOF(t *testing.T) {
	const stopReason = "event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}` +
		"\n\n"

	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
	}{
		{name: "cut mid answer", stream: claudeStreamPartial},
		// message_stop is the end marker of a Claude stream: a stop reason
		// or a [DONE] without it is a cut one.
		{name: "stop reason without message_stop", stream: claudeStreamPartial + stopReason},
		{name: "done without stop reason", stream: claudeStreamPartial + "data: [DONE]\n\n"},
		{name: "message_stop", stream: claudeStreamCompleted, complete: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			_, err := anthropic.OpenAIStreamHandler(
				&meta.Meta{
					Mode:        mode.ChatCompletions,
					OriginModel: "claude",
					ActualModel: "claude",
				},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(tt.stream)),
				},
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

func TestStreamHandlerCleanEOF(t *testing.T) {
	const midStreamError = "event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` +
		"\n\n"

	for _, tt := range []struct {
		name      string
		stream    string
		wantCut   bool
		wantError string
	}{
		{name: "cut mid answer", stream: claudeStreamPartial, wantCut: true},
		{name: "message_stop", stream: claudeStreamCompleted},
		{
			name: "message_stop with a long upstream ID",
			stream: claudeStreamPartial + "event: message_stop\n" +
				`data: {"id":"0123456789abcdef0123456789abcdef01234567","type":"message_stop"}` + "\n\n",
		},
		{
			name: "message_stop outside the type field",
			stream: claudeStreamPartial + "event: ping\n" +
				`data: {"type":"ping","id":"message_stop"}` + "\n\n",
			wantCut: true,
		},
		{
			name:      "error event mid stream",
			stream:    claudeStreamPartial + midStreamError,
			wantError: "overloaded_error",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/messages",
				nil,
			)

			_, err := anthropic.StreamHandler(
				&meta.Meta{
					Mode:        mode.Anthropic,
					OriginModel: "claude",
					ActualModel: "claude",
				},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(tt.stream)),
				},
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "Hel")

			if tt.wantCut {
				assert.Contains(t, body, "upstream_error")
			} else {
				assert.NotContains(t, body, "upstream_error")
			}

			if tt.wantError != "" {
				assert.Contains(t, body, tt.wantError)
			}
		})
	}
}

func TestGeminiStreamHandlerCleanEOF(t *testing.T) {
	const midStreamError = "event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` +
		"\n\n"

	const messageStop = "event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"

	for _, tt := range []struct {
		name      string
		stream    string
		wantCut   bool
		wantError string
	}{
		{name: "cut mid answer", stream: claudeStreamPartial, wantCut: true},
		{name: "completed", stream: claudeStreamCompleted},
		{
			// message_stop ends the message also when no message_delta
			// carried a stop reason, like for the other client formats.
			name:   "completed without a stop reason",
			stream: claudeStreamPartial + messageStop,
		},
		{
			name:      "error event mid stream",
			stream:    claudeStreamPartial + midStreamError,
			wantError: "Overloaded",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/claude:streamGenerateContent",
				nil,
			)

			_, err := anthropic.GeminiStreamHandler(
				&meta.Meta{
					Mode:        mode.Gemini,
					OriginModel: "claude",
					ActualModel: "claude",
				},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(tt.stream)),
				},
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "Hel")

			if tt.wantCut {
				assert.Contains(t, body, "upstream_error")
			} else {
				assert.NotContains(t, body, "upstream_error")
			}

			if tt.wantError != "" {
				assert.Contains(t, body, tt.wantError)
			}
		})
	}
}
