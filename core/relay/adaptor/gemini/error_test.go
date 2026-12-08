package gemini_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// geminiNonStreamHandlers holds the non-stream handlers of a Gemini API
// upstream for every client format.
var geminiNonStreamHandlers = map[string]responseHandler{
	"gemini": gemini.NativeHandler,
	"claude": gemini.ClaudeHandler,
	"openai": gemini.Handler,
}

// openAIClientHandlers holds the handlers of a Gemini API upstream that answer
// a client of an OpenAI API other than the chat completions.
var openAIClientHandlers = map[string]responseHandler{
	"embeddings": gemini.EmbeddingHandler,
	"speech":     gemini.TTSHandler,
	"images":     gemini.ImageHandler,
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
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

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
	gemini   string
	claude   string
	openai   string
}

func TestNonStreamHandlersReportUpstreamError(t *testing.T) {
	t.Parallel()

	// apiError is an error of the Gemini API in the body of a response.
	apiError := func(status string, code int, message string) string {
		return fmt.Sprintf(`{"error":{"code":%d,"message":%q,"status":%q}}`, code, message, status)
	}

	cases := []upstreamError{
		{
			name:       "error of the API with its status",
			statusCode: http.StatusTooManyRequests,
			body:       apiError("RESOURCE_EXHAUSTED", 429, "slow down"),
			reported:   http.StatusTooManyRequests,
			gemini:     `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
			claude:     `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
			openai:     `{"error":{"code":"RESOURCE_EXHAUSTED","message":"slow down","type":"rate_limit_error"}}`,
		},
		{
			name:       "error of the API, an invalid request",
			statusCode: http.StatusBadRequest,
			body:       apiError("INVALID_ARGUMENT", 400, "bad"),
			reported:   http.StatusBadRequest,
			gemini:     `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"code":"INVALID_ARGUMENT","message":"bad","type":"invalid_request_error"}}`,
		},
		{
			name:       "error of the API, no authentication",
			statusCode: http.StatusUnauthorized,
			body:       apiError("UNAUTHENTICATED", 401, "no key"),
			reported:   http.StatusUnauthorized,
			gemini:     `{"error":{"code":401,"message":"no key","status":"UNAUTHENTICATED"}}`,
			claude:     `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`,
			openai:     `{"error":{"code":"UNAUTHENTICATED","message":"no key","type":"authentication_error"}}`,
		},
		{
			name:       "error of the API, the service is unavailable",
			statusCode: http.StatusServiceUnavailable,
			body:       apiError("UNAVAILABLE", 503, "down"),
			reported:   http.StatusServiceUnavailable,
			gemini:     `{"error":{"code":503,"message":"down","status":"UNAVAILABLE"}}`,
			claude:     `{"type":"error","error":{"type":"overloaded_error","message":"down"}}`,
			openai:     `{"error":{"code":"UNAVAILABLE","message":"down","type":"overloaded_error"}}`,
		},
		{
			name:       "error of the API, a failure of the server",
			statusCode: http.StatusInternalServerError,
			body:       apiError("INTERNAL", 500, "boom"),
			reported:   http.StatusInternalServerError,
			gemini:     `{"error":{"code":500,"message":"boom","status":"INTERNAL"}}`,
			claude:     `{"type":"error","error":{"type":"api_error","message":"boom"}}`,
			openai:     `{"error":{"code":"INTERNAL","message":"boom","type":"api_error"}}`,
		},
		{
			name:       "error of the API with a status the OpenAI and Claude APIs do not name",
			statusCode: http.StatusConflict,
			body:       apiError("ABORTED", 409, "conflict"),
			reported:   http.StatusConflict,
			gemini:     `{"error":{"code":409,"message":"conflict","status":"ABORTED"}}`,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"conflict"}}`,
			openai:     `{"error":{"code":"ABORTED","message":"conflict","type":"invalid_request_error"}}`,
		},
		{
			name:       "a page of a gateway, which carries no error",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			reported:   http.StatusBadGateway,
			gemini:     `{"error":{"code":502,"message":"<html><body>502 Bad Gateway</body></html>","status":"upstream_error"}}`,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"<html><body>502 Bad Gateway</body></html>"}}`,
			openai:     `{"error":{"code":"upstream_error","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
		},
		{
			name:       "an empty body",
			statusCode: http.StatusInternalServerError,
			body:       ``,
			reported:   http.StatusInternalServerError,
			gemini:     `{"error":{"code":500,"message":"bad response status code 500","status":"upstream_error"}}`,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"bad response status code 500"}}`,
			openai:     `{"error":{"code":"upstream_error","message":"bad response status code 500","type":"upstream_error"}}`,
		},
		{
			name:       "an error that names no status of the Gemini API",
			statusCode: http.StatusBadRequest,
			body:       `{"error":{"code":400,"message":"bad"}}`,
			reported:   http.StatusBadRequest,
			gemini:     `{"error":{"code":400,"message":"bad"}}`,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"message":"bad","type":"invalid_request_error"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200",
			statusCode: http.StatusOK,
			body:       apiError("INVALID_ARGUMENT", 400, "bad"),
			reported:   http.StatusBadRequest,
			gemini:     `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			openai:     `{"error":{"code":"INVALID_ARGUMENT","message":"bad","type":"invalid_request_error"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200, the service is unavailable",
			statusCode: http.StatusOK,
			body:       apiError("UNAVAILABLE", 503, "down"),
			reported:   http.StatusServiceUnavailable,
			gemini:     `{"error":{"code":503,"message":"down","status":"UNAVAILABLE"}}`,
			claude:     `{"type":"error","error":{"type":"overloaded_error","message":"down"}}`,
			openai:     `{"error":{"code":"UNAVAILABLE","message":"down","type":"overloaded_error"}}`,
		},
	}

	for _, tc := range cases {
		expected := map[string]string{"gemini": tc.gemini, "claude": tc.claude, "openai": tc.openai}

		for format, handler := range geminiNonStreamHandlers {
			t.Run(tc.name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "gemini-2.5-flash",
					ActualModel:  "gemini-2.5-flash",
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

// The handlers of the other APIs of an OpenAI client report an error of the
// upstream in the format of the OpenAI API too.
func TestOpenAIClientHandlersReportUpstreamError(t *testing.T) {
	t.Parallel()

	for name, handler := range openAIClientHandlers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "gemini-2.5-flash",
				ActualModel:  "gemini-2.5-flash",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			for _, tc := range []struct {
				name       string
				statusCode int
			}{
				{name: "a response that failed", statusCode: http.StatusTooManyRequests},
				{name: "an error in a response with HTTP 200", statusCode: http.StatusOK},
			} {
				t.Run(tc.name, func(t *testing.T) {
					_, _, err := serveResponse(
						t,
						handler,
						mt,
						tc.statusCode,
						`{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
					)

					require.NotNil(t, err)
					assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

					body, marshalErr := err.MarshalJSON()
					require.NoError(t, marshalErr)
					assert.JSONEq(
						t,
						`{"error":{"code":"RESOURCE_EXHAUSTED","message":"slow down","type":"rate_limit_error"}}`,
						string(body),
					)
				})
			}
		})
	}
}

// A body that is not a response the handler can read is reported in the format
// of the client too.
func TestNonStreamHandlersReportUnreadableBody(t *testing.T) {
	t.Parallel()

	for format, handler := range geminiNonStreamHandlers {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "gemini-2.5-flash",
				ActualModel:  "gemini-2.5-flash",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			w, _, err := serveResponse(t, handler, mt, http.StatusOK, `{"candidates": [`)

			require.NotNil(t, err)
			assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

			body, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)

			switch format {
			case "gemini":
				assert.Contains(t, string(body), `"status":"aiproxy_error"`)
			case "claude":
				assert.Contains(t, string(body), `"type":"error"`)
				assert.Contains(t, string(body), `"error":{"type":"unmarshal_response_body_failed"`)
			case "openai":
				assert.Contains(t, string(body), `"type":"aiproxy_error"`)
			}

			assert.Empty(t, w.Body.String())
		})
	}
}
