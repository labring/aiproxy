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
