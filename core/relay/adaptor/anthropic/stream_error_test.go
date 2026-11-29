package anthropic_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIStreamHandler_ErrorAfterOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":10,"output_tokens":1}}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}

data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	result, err := anthropic.OpenAIStreamHandler(
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Nil(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(t, output, `"message":"Overloaded"`)
	assert.NotContains(t, output, "[DONE]")
	assert.Equal(t, int64(10), int64(result.Usage.InputTokens))
}
