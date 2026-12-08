package openai_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	streamPartialChunk = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"partial"},"finish_reason":null}]}`
	streamErrorChunk   = `data: {"error":{"message":"upstream overloaded","type":"server_error","code":"server_error"}}`
	streamErrorFinish  = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"error"}]}`
)

func runChatStreamConversion(
	t *testing.T,
	m mode.Mode,
	path string,
	lines ...string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	body := strings.Join(append(lines, "", "data: [DONE]", ""), "\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	mt := &meta.Meta{Mode: m, OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	var err adaptor.Error
	if m == mode.Anthropic {
		_, err = openai.ClaudeStreamHandler(mt, c, resp)
	} else {
		_, err = openai.GeminiStreamHandler(mt, c, resp)
	}

	return w, err
}

func TestClaudeStreamHandlerForwardsMidStreamError(t *testing.T) {
	for name, errLine := range map[string]string{
		"error object":        streamErrorChunk,
		"error finish reason": streamErrorFinish,
	} {
		t.Run(name, func(t *testing.T) {
			w, err := runChatStreamConversion(
				t, mode.Anthropic, "/v1/messages", streamPartialChunk, errLine,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "partial")
			assert.Contains(t, out, "event: error")
			assert.NotContains(t, out, "message_stop")
			assert.NotContains(t, out, `"stop_reason":"error"`)
			assert.NotContains(t, out, "end_turn")
		})
	}
}

func TestClaudeStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	w, err := runChatStreamConversion(t, mode.Anthropic, "/v1/messages", streamErrorChunk)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Empty(t, w.Body.String())
}

func TestGeminiStreamHandlerForwardsMidStreamError(t *testing.T) {
	w, err := runChatStreamConversion(
		t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent",
		streamPartialChunk, streamErrorChunk,
	)
	require.Nil(t, err)

	out := w.Body.String()
	assert.Contains(t, out, "partial")
	assert.Contains(t, out, "upstream overloaded")
}

func TestGeminiStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	w, err := runChatStreamConversion(
		t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent", streamErrorChunk,
	)
	require.NotNil(t, err)
	assert.Contains(t, string(must(err.MarshalJSON())), "upstream overloaded")
	assert.Empty(t, w.Body.String())
}

// An error object is reported from whatever chunk of the stream carries it.
func TestClaudeStreamHandlerReportsErrorBesideAChoice(t *testing.T) {
	const beside = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o",` +
		`"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}],` +
		`"error":{"message":"upstream overloaded","type":"server_error","code":"server_error"}}`

	_, err := runChatStreamConversion(t, mode.Anthropic, "/v1/messages", beside)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Contains(t, string(must(err.MarshalJSON())), "upstream overloaded")
}

// The native OpenAI stream reports a failure a chunk carries the same way the
// conversions of the stream do: the relay can retry before anything was sent,
// and a stream that already sent output is not ended as a success.
func TestNativeStreamHandlerReportsErrorChunk(t *testing.T) {
	gin.SetMode(gin.TestMode)

	run := func(t *testing.T, lines ...string) (*httptest.ResponseRecorder, adaptor.Error) {
		t.Helper()

		body := strings.Join(append(lines, "", "data: [DONE]", ""), "\n\n")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(body)),
		}

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/chat/completions",
			nil,
		)

		mt := &meta.Meta{Mode: mode.ChatCompletions, OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

		_, err := openai.StreamHandler(mt, c, resp, nil)

		return w, err
	}

	// An error object that arrives before any output is returned to the relay,
	// which can retry the request on another channel.
	w, err := run(t, streamErrorChunk)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Empty(t, w.Body.String())

	// An error that arrives after output is passed on in the chunk it arrived
	// in, and the stream does not end as if it had completed.
	w, err = run(t, streamPartialChunk, streamErrorChunk)
	require.Nil(t, err)

	out := w.Body.String()
	assert.Contains(t, out, "partial")
	assert.Contains(t, out, "upstream overloaded")
	assert.NotContains(t, out, "[DONE]")

	// A stream that ends with an error finish reason passes the chunk on, and
	// does not grow the end of a completed stream.
	w, err = run(t, streamPartialChunk, streamErrorFinish)
	require.Nil(t, err)
	assert.Contains(t, w.Body.String(), "finish_reason\":\"error")
	assert.NotContains(t, w.Body.String(), "[DONE]")
}

// A chunk that carries its usage and no choice is the one a stream reports
// last when the client asks for the usage: it is read for an error, carries
// none, and its usage reaches the client.
func TestChatStreamHandlersFinishOnUsageChunkWithoutChoice(t *testing.T) {
	const usageChunk = `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o",` +
		`"choices":[],"usage":{"prompt_tokens":25,"completion_tokens":3,"total_tokens":28}}`

	cases := map[mode.Mode]struct {
		path  string
		usage string
	}{
		mode.Anthropic: {"/v1/messages", `"output_tokens":3`},
		mode.Gemini:    {"/v1beta/models/gpt-4o:streamGenerateContent", `"promptTokenCount":25`},
	}

	for m, tc := range cases {
		t.Run(m.String(), func(t *testing.T) {
			w, err := runChatStreamConversion(t, m, tc.path, streamPartialChunk, usageChunk)

			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "partial")
			assert.Contains(t, out, tc.usage)
		})
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}

	return b
}

// The error a stream carries is reported in the format of the client, with the
// type the upstream named and the status its code calls for.
func TestChatStreamHandlersReportErrorInTheClientFormat(t *testing.T) {
	const rateLimit = `data: {"error":{"message":"slow down","type":"rate_limit_error","code":"rate_limit_exceeded"}}`

	w, err := runChatStreamConversion(t, mode.Anthropic, "/v1/messages", rateLimit)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
	assert.JSONEq(
		t,
		`{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
		string(must(err.MarshalJSON())),
	)
	assert.Empty(t, w.Body.String())

	w, err = runChatStreamConversion(
		t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent", rateLimit,
	)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
	assert.JSONEq(
		t,
		`{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
		string(must(err.MarshalJSON())),
	)
	assert.Empty(t, w.Body.String())

	// A failure of the server is api_error to a Claude client.
	_, err = runChatStreamConversion(t, mode.Anthropic, "/v1/messages", streamErrorChunk)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.JSONEq(
		t,
		`{"type":"error","error":{"type":"api_error","message":"upstream overloaded"}}`,
		string(must(err.MarshalJSON())),
	)
}

// An error a stream carries after output ends the stream in the format of the
// client.
func TestChatStreamHandlersForwardErrorInTheClientFormat(t *testing.T) {
	w, err := runChatStreamConversion(
		t,
		mode.Anthropic,
		"/v1/messages",
		streamPartialChunk,
		streamErrorChunk,
	)
	require.Nil(t, err)

	var claudeErr relaymodel.AnthropicErrorResponse

	require.NoError(t, json.Unmarshal([]byte(lastStreamDataFrame(t, w.Body.String())), &claudeErr))
	assert.Equal(t, "error", claudeErr.Type)
	assert.Equal(t, "api_error", claudeErr.Error.Type)
	assert.Equal(t, "upstream overloaded", claudeErr.Error.Message)

	w, err = runChatStreamConversion(
		t,
		mode.Gemini,
		"/v1beta/models/gpt-4o:streamGenerateContent",
		streamPartialChunk,
		streamErrorChunk,
	)
	require.Nil(t, err)

	var geminiErr relaymodel.GeminiErrorResponse

	require.NoError(t, json.Unmarshal([]byte(lastStreamDataFrame(t, w.Body.String())), &geminiErr))
	assert.Equal(t, "upstream overloaded", geminiErr.Error.Message)
	assert.Equal(t, "UNAVAILABLE", geminiErr.Error.Status)
	assert.Equal(t, http.StatusBadGateway, geminiErr.Error.Code)
}
