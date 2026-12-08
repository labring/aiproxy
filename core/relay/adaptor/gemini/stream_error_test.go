package gemini_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

const geminiStreamErrorChunk = `data: {"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}

`

const geminiStreamTextChunk = `data: {"candidates":[{"content":{"parts":[{"text":"Hello"}]}}]}

`

type geminiStreamHandler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)

func runGeminiStream(
	t *testing.T,
	handler geminiStreamHandler,
	requestMode mode.Mode,
	stream string,
) (*httptest.ResponseRecorder, error) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := handler(
		&meta.Meta{Mode: requestMode, OriginModel: "gemini-2.5-pro"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(stream)),
		},
	)

	return recorder, err
}

var geminiStreamHandlers = []struct {
	name    string
	handler geminiStreamHandler
	mode    mode.Mode
}{
	{name: "openai", handler: gemini.StreamHandler, mode: mode.ChatCompletions},
	{name: "claude", handler: gemini.ClaudeStreamHandler, mode: mode.Anthropic},
}

func TestStreamHandlersReturnStreamErrorBeforeOutput(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStream(t, h.handler, h.mode, geminiStreamErrorChunk)

			var apiErr adaptor.Error

			require.ErrorAs(t, err, &apiErr)
			require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode())
			require.Contains(t, err.Error(), "The model is overloaded")
			require.Empty(t, recorder.Body.String())
		})
	}
}

// The error of a stream is reported in the format of the client after output
// too, as an event that ends the stream.
func TestStreamHandlersForwardStreamErrorAfterOutput(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStream(
				t, h.handler, h.mode, geminiStreamTextChunk+geminiStreamErrorChunk,
			)

			require.NoError(t, err)

			body := recorder.Body.String()
			require.Contains(t, body, "Hello")
			require.Contains(t, body, "The model is overloaded")
			require.NotContains(t, body, "[DONE]")
			require.NotContains(t, body, "message_stop")
		})
	}
}

func TestStreamHandlersForwardStreamErrorInTheClientFormat(t *testing.T) {
	recorder, err := runGeminiStream(
		t, gemini.StreamHandler, mode.ChatCompletions, geminiStreamTextChunk+geminiStreamErrorChunk,
	)
	require.NoError(t, err)
	require.Contains(
		t,
		recorder.Body.String(),
		`data: {"error":{"code":"UNAVAILABLE","message":"The model is overloaded. Please try again later.","type":"overloaded_error"}}`,
	)

	recorder, err = runGeminiStream(
		t, gemini.ClaudeStreamHandler, mode.Anthropic, geminiStreamTextChunk+geminiStreamErrorChunk,
	)
	require.NoError(t, err)
	require.Contains(
		t,
		recorder.Body.String(),
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"The model is overloaded. Please try again later.\"}}",
	)
}

func TestStreamHandlerStreamErrorStatus(t *testing.T) {
	for _, tt := range []struct {
		name   string
		chunk  string
		status int
	}{
		{
			name:   "http status",
			chunk:  `data: {"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`,
			status: http.StatusTooManyRequests,
		},
		{
			name:   "missing code",
			chunk:  `data: {"error":{"message":"boom","status":"INTERNAL"}}`,
			status: http.StatusBadGateway,
		},
		{
			name:   "non http code",
			chunk:  `data: {"error":{"code":3,"message":"invalid","status":"INVALID_ARGUMENT"}}`,
			status: http.StatusBadGateway,
		},
		{
			name:   "empty message",
			chunk:  `data: {"error":{"code":503,"status":"UNAVAILABLE"}}`,
			status: http.StatusServiceUnavailable,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runGeminiStream(t, gemini.StreamHandler, mode.ChatCompletions, tt.chunk)

			var apiErr adaptor.Error

			require.ErrorAs(t, err, &apiErr)
			require.Equal(t, tt.status, apiErr.StatusCode())
		})
	}
}

// failingBody returns the given data and then a read error, like a dropped
// upstream connection.
type failingBody struct {
	data io.Reader
}

func (b failingBody) Read(p []byte) (int, error) {
	n, err := b.data.Read(p)
	if errors.Is(err, io.EOF) {
		return n, io.ErrUnexpectedEOF
	}

	return n, err
}

func (failingBody) Close() error { return nil }

func runGeminiStreamReadError(
	t *testing.T,
	handler geminiStreamHandler,
	requestMode mode.Mode,
	stream string,
) (*httptest.ResponseRecorder, error) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := handler(
		&meta.Meta{Mode: requestMode, OriginModel: "gemini-2.5-pro"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       failingBody{data: strings.NewReader(stream)},
		},
	)

	return recorder, err
}

func TestStreamHandlersReturnReadErrorBeforeOutput(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStreamReadError(t, h.handler, h.mode, "")

			var apiErr adaptor.Error

			require.ErrorAs(t, err, &apiErr)
			require.Equal(t, http.StatusBadGateway, apiErr.StatusCode())
			require.Empty(t, recorder.Body.String())
		})
	}
}

func TestStreamHandlersForwardReadErrorAfterOutput(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStreamReadError(
				t, h.handler, h.mode, geminiStreamTextChunk,
			)

			require.NoError(t, err)

			body := recorder.Body.String()
			require.Contains(t, body, "Hello")
			require.Contains(t, body, `"upstream_error"`)
			require.NotContains(t, body, "[DONE]")
			require.NotContains(t, body, "message_stop")
		})
	}
}

func TestStreamHandlersReportStreamErrorOnceWhenReadFailsAfter(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStreamReadError(
				t, h.handler, h.mode, geminiStreamTextChunk+geminiStreamErrorChunk,
			)

			require.NoError(t, err)

			body := recorder.Body.String()
			require.Equal(t, 1, strings.Count(body, "The model is overloaded"))
			require.NotContains(t, body, "unexpected EOF")
			require.NotContains(t, body, "[DONE]")
			require.NotContains(t, body, "message_stop")
		})
	}
}

// geminiStreamCompleted holds a Gemini stream that ends normally.
const geminiStreamCompleted = geminiStreamTextChunk +
	`data: {"candidates":[{"content":{"parts":[{"text":"!"}],"role":"model"},"index":0,"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}}

`

func TestNativeStreamHandlerReturnsReadErrorBeforeOutput(t *testing.T) {
	recorder, err := runGeminiStreamReadError(t, gemini.NativeStreamHandler, mode.Gemini, "")

	var apiErr adaptor.Error

	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode())
	require.Empty(t, recorder.Body.String())
}

// An error the upstream sends before any output is reported as one, so that
// the relay can retry the request.
func TestNativeStreamHandlerReturnsStreamErrorBeforeOutput(t *testing.T) {
	recorder, err := runGeminiStream(
		t,
		gemini.NativeStreamHandler,
		mode.Gemini,
		geminiStreamErrorChunk,
	)

	var apiErr adaptor.Error

	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode())

	body, marshalErr := apiErr.MarshalJSON()
	require.NoError(t, marshalErr)
	require.JSONEq(
		t,
		`{"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}`,
		string(body),
	)
	require.Empty(t, recorder.Body.String())
}

// An error the upstream sends after output is passed on as it is, and a
// failure to read the stream after it is not reported again.
func TestNativeStreamHandlerPassesStreamErrorOnAfterOutput(t *testing.T) {
	recorder, err := runGeminiStreamReadError(
		t, gemini.NativeStreamHandler, mode.Gemini, geminiStreamTextChunk+geminiStreamErrorChunk,
	)

	require.NoError(t, err)

	body := recorder.Body.String()
	require.Contains(t, body, "Hello")
	require.Equal(t, 1, strings.Count(body, "The model is overloaded"))
	require.NotContains(t, body, "unexpected EOF")
}

func TestNativeStreamHandlerForwardsReadErrorAfterOutput(t *testing.T) {
	recorder, err := runGeminiStreamReadError(
		t, gemini.NativeStreamHandler, mode.Gemini, geminiStreamTextChunk,
	)

	require.NoError(t, err)

	body := recorder.Body.String()
	require.Contains(t, body, "Hello")
	require.Contains(
		t,
		body,
		`data: {"error":{"message":"unexpected EOF","status":"upstream_error","code":502}}`,
	)
	require.NotContains(t, body, "finishReason")
}

func TestNativeStreamHandlerIgnoresReadErrorAfterFinishReason(t *testing.T) {
	recorder, err := runGeminiStreamReadError(
		t, gemini.NativeStreamHandler, mode.Gemini, geminiStreamCompleted,
	)

	require.NoError(t, err)

	body := recorder.Body.String()
	require.Contains(t, body, "finishReason")
	require.NotContains(t, body, "unexpected EOF")
}

func TestStreamHandlersIgnoreReadErrorAfterFinishReason(t *testing.T) {
	for _, h := range geminiStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			recorder, err := runGeminiStreamReadError(t, h.handler, h.mode, geminiStreamCompleted)

			require.NoError(t, err)

			body := recorder.Body.String()
			require.Contains(t, body, "Hello")
			require.Contains(t, body, "!")
			require.NotContains(t, body, "unexpected EOF")

			if h.mode == mode.Anthropic {
				require.Contains(t, body, `"stop_reason":"end_turn"`)
				require.Contains(t, body, "message_stop")
			} else {
				require.Contains(t, body, `"finish_reason":"stop"`)
				require.Contains(t, body, "[DONE]")
			}
		})
	}
}
