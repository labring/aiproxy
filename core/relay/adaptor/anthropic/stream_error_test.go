package anthropic_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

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

func TestOpenAIStreamHandler_ReadErrorAfterOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":10,"output_tokens":1}}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}

`

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := anthropic.OpenAIStreamHandler(
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(io.MultiReader(
				strings.NewReader(body),
				iotest.ErrReader(errors.New("connection reset by peer")),
			)),
		},
	)
	require.Nil(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(t, output, "connection reset by peer")
	assert.NotContains(t, output, "[DONE]")
}

func TestOpenAIStreamHandler_ReadErrorBeforeOutput(t *testing.T) {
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
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(
				iotest.ErrReader(errors.New("connection reset by peer")),
			),
		},
	)
	require.Error(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Contains(t, err.Error(), "connection reset by peer")
	assert.Empty(t, recorder.Body.String())
}

func TestOpenAIStreamHandler_SkipsUnparseableLineAfterOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":10,"output_tokens":1}}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}

data: not json

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

`

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := anthropic.OpenAIStreamHandler(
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
	assert.Contains(t, output, `"content":"lo"`)
	assert.Contains(t, output, `"finish_reason":"stop"`)
	assert.NotContains(t, output, `"error"`)
	assert.Contains(t, output, "[DONE]")
}

func TestGeminiStreamHandler_ErrorBeforeOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/claude:streamGenerateContent",
		nil,
	)

	_, err := anthropic.GeminiStreamHandler(
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Error(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
	assert.Contains(t, err.Error(), "Overloaded")
	assert.Empty(t, recorder.Body.String())
}

func TestGeminiStreamHandler_ErrorAfterOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":10,"output_tokens":1}}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}

data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/claude:streamGenerateContent",
		nil,
	)

	result, err := anthropic.GeminiStreamHandler(
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Nil(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"text":"Hel"`)
	assert.Contains(t, output, `"message":"Overloaded"`)
	assert.Contains(t, output, `"status":"overloaded_error"`)
	assert.Equal(t, "msg_1", result.UpstreamID)
}
