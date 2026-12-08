package anthropic_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// claudeNonStreamHandlers holds the non-stream handlers of a Claude API
// upstream for every client format.
var claudeNonStreamHandlers = map[string]responseHandler{
	"claude": anthropic.Handler,
	"openai": anthropic.OpenAIHandler,
	"gemini": anthropic.GeminiHandler,
}

// serveResponse answers like an upstream that sends the status and the body.
func serveResponse(
	t *testing.T,
	handler responseHandler,
	mt *meta.Meta,
	statusCode int,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	return w, result, err
}

// upstreamError is an error of the upstream as every client format receives
// it.
type upstreamError struct {
	name string
	// the status the upstream answered with and the body of the error
	statusCode int
	body       string
	// reported is the status the client receives
	reported int
	claude   string
	openai   string
	gemini   string
}

func TestNonStreamHandlersReportUpstreamError(t *testing.T) {
	t.Parallel()

	// apiError is an error of the API in the body of a response.
	apiError := func(typ, message string) string {
		return fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":%q}}`, typ, message)
	}

	cases := []upstreamError{
		{
			name:       "error of the API with its status",
			statusCode: http.StatusTooManyRequests,
			body:       apiError("rate_limit_error", "slow down"),
			reported:   http.StatusTooManyRequests,
			claude:     `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
			openai:     `{"error":{"code":"rate_limit_error","message":"slow down","type":"rate_limit_error"}}`,
			gemini:     `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
		},
		{
			name:       "error of the API, an invalid request",
			statusCode: http.StatusBadRequest,
			body:       apiError("invalid_request_error", "bad"),
			reported:   http.StatusBadRequest,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"code":"invalid_request_error","message":"bad","type":"invalid_request_error"}}`,
			gemini:     `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:       "error of the API, a failure of the server",
			statusCode: http.StatusInternalServerError,
			body:       apiError("api_error", "boom"),
			reported:   http.StatusInternalServerError,
			claude:     `{"type":"error","error":{"type":"api_error","message":"boom"}}`,
			openai:     `{"error":{"code":"api_error","message":"boom","type":"api_error"}}`,
			gemini:     `{"error":{"code":500,"message":"boom","status":"INTERNAL"}}`,
		},
		{
			name:       "error of the API, the service is unavailable",
			statusCode: http.StatusServiceUnavailable,
			body:       apiError("api_error", "down"),
			reported:   http.StatusServiceUnavailable,
			claude:     `{"type":"error","error":{"type":"api_error","message":"down"}}`,
			openai:     `{"error":{"code":"api_error","message":"down","type":"api_error"}}`,
			gemini:     `{"error":{"code":503,"message":"down","status":"UNAVAILABLE"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200",
			statusCode: http.StatusOK,
			body:       apiError("invalid_request_error", "bad"),
			reported:   http.StatusBadRequest,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"code":"invalid_request_error","message":"bad","type":"invalid_request_error"}}`,
			gemini:     `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200, a failure of the server",
			statusCode: http.StatusOK,
			body:       apiError("api_error", "boom"),
			reported:   http.StatusInternalServerError,
			claude:     `{"type":"error","error":{"type":"api_error","message":"boom"}}`,
			openai:     `{"error":{"code":"api_error","message":"boom","type":"api_error"}}`,
			gemini:     `{"error":{"code":500,"message":"boom","status":"INTERNAL"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200, no authentication",
			statusCode: http.StatusOK,
			body:       apiError("authentication_error", "no key"),
			reported:   http.StatusUnauthorized,
			claude:     `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`,
			openai:     `{"error":{"code":"authentication_error","message":"no key","type":"authentication_error"}}`,
			gemini:     `{"error":{"code":401,"message":"no key","status":"UNAUTHENTICATED"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200, an overload",
			statusCode: http.StatusOK,
			body:       `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`,
			reported:   http.StatusTooManyRequests,
			claude:     `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`,
			openai:     `{"error":{"code":"overloaded_error","message":"busy","type":"overloaded_error"}}`,
			gemini:     `{"error":{"code":429,"message":"busy","status":"UNAVAILABLE"}}`,
		},
		{
			name:       "error of a gateway in a response with HTTP 200",
			statusCode: http.StatusOK,
			body:       `{"error":{"message":"bad","type":"invalid_request_error","code":"x"}}`,
			reported:   http.StatusBadGateway,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"code":"invalid_request_error","message":"bad","type":"invalid_request_error"}}`,
			gemini:     `{"error":{"code":502,"message":"bad","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:       "error of a gateway in a response with HTTP 200, without a type",
			statusCode: http.StatusOK,
			body:       `{"error":{"message":"bad"}}`,
			reported:   http.StatusBadGateway,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"bad"}}`,
			openai:     `{"error":{"code":"upstream_error","message":"bad","type":"upstream_error"}}`,
			gemini:     `{"error":{"code":502,"message":"bad","status":"upstream_error"}}`,
		},
		{
			name:       "a page of a gateway, which carries no error",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			reported:   http.StatusBadGateway,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"<html><body>502 Bad Gateway</body></html>"}}`,
			openai:     `{"error":{"code":"upstream_error","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
			gemini:     `{"error":{"code":502,"message":"<html><body>502 Bad Gateway</body></html>","status":"upstream_error"}}`,
		},
		{
			name:       "an empty body",
			statusCode: http.StatusInternalServerError,
			body:       ``,
			reported:   http.StatusInternalServerError,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"bad response status code 500"}}`,
			openai:     `{"error":{"code":"upstream_error","message":"bad response status code 500","type":"upstream_error"}}`,
			gemini:     `{"error":{"code":500,"message":"bad response status code 500","status":"upstream_error"}}`,
		},
	}

	for _, tc := range cases {
		expected := map[string]string{"claude": tc.claude, "openai": tc.openai, "gemini": tc.gemini}

		for format, handler := range claudeNonStreamHandlers {
			t.Run(tc.name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "claude-sonnet-4-5",
					ActualModel:  "claude-sonnet-4-5",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				w, result, err := serveResponse(t, handler, mt, tc.statusCode, tc.body)

				require.NotNil(t, err)
				assert.Equal(t, tc.reported, err.StatusCode())

				body, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, expected[format], string(body))

				// An error is not billed, and nothing was sent, so that the relay
				// can retry the request.
				assert.Equal(t, model.Usage{}, result.Usage)
				assert.Empty(t, w.Body.String())
			})
		}
	}
}

// A body that is not a message is reported in the format of the client too.
func TestNonStreamHandlersReportUnparseableBody(t *testing.T) {
	t.Parallel()

	for format, handler := range claudeNonStreamHandlers {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "claude-sonnet-4-5",
				ActualModel:  "claude-sonnet-4-5",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			w, _, err := serveResponse(t, handler, mt, http.StatusOK, `{"id": "msg_1",`)

			require.NotNil(t, err)
			assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

			body, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)

			switch format {
			case "claude":
				assert.Contains(t, string(body), `"type":"error"`)
				assert.Contains(t, string(body), `"error":{"type":"unmarshal_response_body_failed"`)
			case "openai":
				assert.Contains(t, string(body), `"type":"aiproxy_error"`)
			case "gemini":
				assert.Contains(t, string(body), `"code":500`)
			}

			assert.Empty(t, w.Body.String())
		})
	}
}

// An answer is told by its type: one that names an error in its content is
// answered, without its body being read as the error of the upstream.
func TestNonStreamHandlersAnswerMessageThatNamesAnError(t *testing.T) {
	t.Parallel()

	const body = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5",` +
		`"content":[{"type":"tool_use","id":"toolu_1","name":"report","input":{"level":"error"}}],` +
		`"stop_reason":"tool_use","usage":{"input_tokens":25,"output_tokens":40}}`

	for format, handler := range claudeNonStreamHandlers {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "claude-sonnet-4-5",
				ActualModel:  "claude-sonnet-4-5",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			w, result, err := serveResponse(t, handler, mt, http.StatusOK, body)

			require.Nil(t, err)
			assert.NotEmpty(t, w.Body.String())
			assert.Equal(t, int64(25), int64(result.Usage.InputTokens))
			assert.Equal(t, int64(40), int64(result.Usage.OutputTokens))
		})
	}
}

// An error the upstream sends as the first event of a stream is reported in
// the format of the client before anything is sent.
func TestStreamHandlerReportsErrorEventToClaudeClient(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	mt := &meta.Meta{
		Mode:         mode.Anthropic,
		OriginModel:  "claude",
		ActualModel:  "claude",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	_, err := anthropic.StreamHandler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body: io.NopCloser(strings.NewReader(
			"event: error\ndata: " + `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n",
		)),
	})

	require.NotNil(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

	body, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	assert.JSONEq(
		t,
		`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
		string(body),
	)
	assert.Empty(t, w.Body.String())
}

// The message of an event that cannot be read is the failure itself, without
// the text of an error in another format around it.
func TestStreamEventErrorReportsEventThatCannotBeRead(t *testing.T) {
	t.Parallel()

	err := anthropic.StreamEventError([]byte(`{"type":"content_block_delta","delta":`))

	require.NotNil(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

	body, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	var reported relaymodel.AnthropicErrorResponse

	require.NoError(t, sonic.Unmarshal(body, &reported))
	assert.Equal(t, "error", reported.Type)
	assert.Equal(t, "unmarshal_response", reported.Error.Type)
	assert.NotEmpty(t, reported.Error.Message)
	assert.NotContains(t, reported.Error.Message, "status code:")
}

// An error the upstream sends as an event of a stream is reported with the
// status its type calls for, the same status the same error would get in the
// body of a response, to an OpenAI client and to a Gemini client.
func TestStreamHandlerReportsErrorEventWithTheStatusOfItsType(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name   string
		event  string
		format string
		path   string
		status int
	}{
		{
			name:   "overloaded to openai",
			event:  `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			format: "openai",
			path:   "/v1/chat/completions",
			status: http.StatusTooManyRequests,
		},
		{
			name:   "api error to openai",
			event:  `{"type":"error","error":{"type":"api_error","message":"Internal"}}`,
			format: "openai",
			path:   "/v1/chat/completions",
			status: http.StatusInternalServerError,
		},
		{
			name:   "invalid request to openai",
			event:  `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			format: "openai",
			path:   "/v1/chat/completions",
			status: http.StatusBadRequest,
		},
		{
			name:   "overloaded to gemini",
			event:  `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			format: "gemini",
			path:   "/v1beta/models/m:streamGenerateContent",
			status: http.StatusTooManyRequests,
		},
		{
			name:   "api error to gemini",
			event:  `{"type":"error","error":{"type":"api_error","message":"Internal"}}`,
			format: "gemini",
			path:   "/v1beta/models/m:streamGenerateContent",
			status: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				Mode:        mode.Anthropic,
				OriginModel: "claude",
				ActualModel: "claude",
			}

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.path, nil)

			body := "data: " + tc.event + "\n\ndata: [DONE]\n\n"

			var err adaptor.Error

			if tc.format == "openai" {
				_, err = anthropic.OpenAIStreamHandler(mt, c, &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(body)),
				})
			} else {
				_, err = anthropic.GeminiStreamHandler(mt, c, &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(body)),
				})
			}

			require.NotNil(t, err)
			assert.Equal(t, tc.status, err.StatusCode())
		})
	}
}
