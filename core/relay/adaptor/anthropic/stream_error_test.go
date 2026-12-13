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
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// claudeStreamPartial holds a Claude stream up to its first piece of output.
const claudeStreamPartial = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":10,"output_tokens":1}}}` +
	"\n\n" +
	"event: content_block_delta\n" +
	`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}` +
	"\n\n"

// claudeStreamCompleted holds a Claude stream that ends normally.
const claudeStreamCompleted = claudeStreamPartial +
	"event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}` +
	"\n\n" +
	"event: message_stop\n" +
	`data: {"type":"message_stop"}` +
	"\n\n"

var claudeNativeStreamHandlers = []struct {
	name    string
	handler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)
	mode    mode.Mode
	// errorBody is the error the client format receives for a failed stream.
	errorBody string
	// ended marks the last piece the client format receives for a complete answer.
	ended string
}{
	{
		name:      "claude",
		handler:   anthropic.StreamHandler,
		mode:      mode.Anthropic,
		errorBody: `{"type":"error","error":{"type":"upstream_error","message":"connection reset by peer"}}`,
		ended:     "message_stop",
	},
	{
		name:      "gemini",
		handler:   anthropic.GeminiStreamHandler,
		mode:      mode.Gemini,
		errorBody: `{"error":{"code":502,"message":"connection reset by peer","status":"upstream_error"}}`,
		ended:     "finishReason",
	},
}

// runClaudeStreamWithReadError answers like an upstream whose connection
// drops after the given part of the stream.
func runClaudeStreamWithReadError(
	t *testing.T,
	handler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error),
	m mode.Mode,
	prefix string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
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

	result, err := handler(
		&meta.Meta{Mode: m, OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(io.MultiReader(
				strings.NewReader(prefix),
				iotest.ErrReader(errors.New("connection reset by peer")),
			)),
		},
	)

	return recorder, result, err
}

func TestNativeStreamHandlersReturnReadErrorBeforeOutput(t *testing.T) {
	for _, h := range claudeNativeStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, _, err := runClaudeStreamWithReadError(t, h.handler, h.mode, "")
			require.Error(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())

			body, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, h.errorBody, string(body))
			assert.Empty(t, recorder.Body.String())
		})
	}
}

func TestNativeStreamHandlersForwardReadErrorAfterOutput(t *testing.T) {
	for _, h := range claudeNativeStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, result, err := runClaudeStreamWithReadError(
				t, h.handler, h.mode, claudeStreamPartial,
			)
			require.NoError(t, err)

			output := recorder.Body.String()
			assert.Contains(t, output, "Hel")
			assert.Contains(t, output, "connection reset by peer")
			assert.NotContains(t, output, h.ended)
			assert.Equal(t, int64(10), int64(result.Usage.InputTokens))
		})
	}
}

func TestNativeStreamHandlersIgnoreReadErrorAfterCompleted(t *testing.T) {
	for _, h := range claudeNativeStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, result, err := runClaudeStreamWithReadError(
				t, h.handler, h.mode, claudeStreamCompleted,
			)
			require.NoError(t, err)

			output := recorder.Body.String()
			assert.Contains(t, output, h.ended)
			assert.NotContains(t, output, "connection reset by peer")
			assert.Equal(t, int64(10), int64(result.Usage.InputTokens))
		})
	}
}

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

func TestOpenAIStreamHandler_IgnoresReadErrorAfterMessageStop(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	result, err := anthropic.OpenAIStreamHandler(
		&meta.Meta{OriginModel: "claude", ActualModel: "claude"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(io.MultiReader(
				strings.NewReader(claudeStreamCompleted),
				iotest.ErrReader(errors.New("connection reset by peer")),
			)),
		},
	)
	require.NoError(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(t, output, `"finish_reason":"stop"`)
	assert.NotContains(t, output, "connection reset by peer")
	assert.Contains(t, output, "[DONE]")
	assert.EqualValues(t, int64(10), result.Usage.InputTokens)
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

data: {"type":"message_stop"}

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
	assert.Contains(t, output, `"status":"UNAVAILABLE"`)
	assert.Equal(t, "msg_1", result.UpstreamID)
}
