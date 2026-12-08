package openai_test

import (
	"fmt"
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

type responseHandler func(
	*meta.Meta,
	*gin.Context,
	*http.Response,
) (adaptor.DoResponseResult, adaptor.Error)

// clientHandlers holds the handlers of a chat completions upstream of the
// OpenAI API for the chat completions, messages and generateContent clients.
var clientHandlers = map[string]struct {
	handler responseHandler
	mode    mode.Mode
}{
	"openai": {
		handler: func(mt *meta.Meta, c *gin.Context, resp *http.Response) (adaptor.DoResponseResult, adaptor.Error) {
			return openai.Handler(mt, c, resp, nil)
		},
		mode: mode.ChatCompletions,
	},
	"claude": {handler: openai.ClaudeHandler, mode: mode.Anthropic},
	"gemini": {handler: openai.GeminiHandler, mode: mode.Gemini},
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
	openai   string
	claude   string
	gemini   string
}

func TestNonStreamHandlersReportUpstreamError(t *testing.T) {
	t.Parallel()

	// apiError is an error of the OpenAI API in the body of a response.
	apiError := func(message, typ, code string) string {
		return fmt.Sprintf(`{"error":{"message":%q,"type":%q,"code":%q}}`, message, typ, code)
	}

	cases := []upstreamError{
		{
			name:       "error of the API with its status",
			statusCode: http.StatusTooManyRequests,
			body:       apiError("slow down", "rate_limit_error", "rate_limit_exceeded"),
			reported:   http.StatusTooManyRequests,
			openai:     `{"error":{"code":"rate_limit_exceeded","message":"slow down","type":"rate_limit_error"}}`,
			claude:     `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
			gemini:     `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
		},
		{
			name:       "error of the API, no authentication",
			statusCode: http.StatusUnauthorized,
			body:       apiError("no key", "authentication_error", "invalid_api_key"),
			reported:   http.StatusUnauthorized,
			openai:     `{"error":{"code":"invalid_api_key","message":"no key","type":"authentication_error"}}`,
			claude:     `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`,
			gemini:     `{"error":{"code":401,"message":"no key","status":"UNAUTHENTICATED"}}`,
		},
		{
			name:       "error of the API, a failure of the server",
			statusCode: http.StatusInternalServerError,
			body:       apiError("boom", "server_error", "server_error"),
			reported:   http.StatusInternalServerError,
			openai:     `{"error":{"code":"server_error","message":"boom","type":"server_error"}}`,
			claude:     `{"type":"error","error":{"type":"api_error","message":"boom"}}`,
			gemini:     `{"error":{"code":500,"message":"boom","status":"INTERNAL"}}`,
		},
		{
			name:       "error of the API, the service is unavailable",
			statusCode: http.StatusServiceUnavailable,
			body:       apiError("down", "server_error", "server_error"),
			reported:   http.StatusServiceUnavailable,
			openai:     `{"error":{"code":"server_error","message":"down","type":"server_error"}}`,
			claude:     `{"type":"error","error":{"type":"api_error","message":"down"}}`,
			gemini:     `{"error":{"code":503,"message":"down","status":"UNAVAILABLE"}}`,
		},
		{
			name:       "an error without a type",
			statusCode: http.StatusBadRequest,
			body:       `{"error":{"message":"bad","code":"x"}}`,
			reported:   http.StatusBadRequest,
			openai:     `{"error":{"code":"x","message":"bad","type":"upstream_error"}}`,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"bad"}}`,
			gemini:     `{"error":{"code":400,"message":"bad","status":"upstream_error"}}`,
		},
		{
			name:       "a page of a gateway, which carries no error",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			reported:   http.StatusBadGateway,
			openai:     `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error","param":"502"}}`,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"<html><body>502 Bad Gateway</body></html>"}}`,
			gemini:     `{"error":{"code":502,"message":"<html><body>502 Bad Gateway</body></html>","status":"upstream_error"}}`,
		},
		{
			name:       "no body",
			statusCode: http.StatusServiceUnavailable,
			reported:   http.StatusServiceUnavailable,
			openai:     `{"error":{"code":"bad_response","message":"bad response status code 503","type":"upstream_error","param":"503"}}`,
			claude:     `{"type":"error","error":{"type":"upstream_error","message":"bad response status code 503"}}`,
			gemini:     `{"error":{"code":503,"message":"bad response status code 503","status":"upstream_error"}}`,
		},
		{
			name:       "error of the API in a response with HTTP 200",
			statusCode: http.StatusOK,
			body:       `{"error":{"message":"bad","type":"invalid_request_error"}}`,
			reported:   http.StatusBadGateway,
			openai:     `{"error":{"message":"bad","type":"invalid_request_error"}}`,
			claude:     `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			gemini:     `{"error":{"code":502,"message":"bad","status":"INVALID_ARGUMENT"}}`,
		},
	}

	for _, tc := range cases {
		expected := map[string]string{"openai": tc.openai, "claude": tc.claude, "gemini": tc.gemini}

		for format, h := range clientHandlers {
			t.Run(tc.name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{Mode: h.mode, OriginModel: "m", ActualModel: "m"}

				w, result, err := serveResponse(t, h.handler, mt, tc.statusCode, tc.body)

				require.NotNil(t, err)
				assert.Equal(t, tc.reported, err.StatusCode())

				body, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, expected[format], string(body))

				// An error is not billed, and nothing was sent, so that the relay
				// can retry the request.
				assert.Zero(t, result.Usage.TotalTokens)
				assert.Empty(t, w.Body.String())
			})
		}
	}
}

// An adaptor that reads the errors of its upstream with GetError reports them
// in the format of the request.
func TestErrorToClient(t *testing.T) {
	t.Parallel()

	e := relaymodel.OpenAIError{
		Message: "slow down",
		Type:    "rate_limit_error",
		Code:    "rate_limit_exceeded",
	}

	for format, tc := range map[string]struct {
		mode mode.Mode
		want string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			want: `{"error":{"code":"rate_limit_exceeded","message":"slow down","type":"rate_limit_error"}}`,
		},
		"claude": {
			mode: mode.Anthropic,
			want: `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			want: `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`,
		},
	} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			reported, err := openai.ErrorToClient(
				&meta.Meta{Mode: tc.mode},
				http.StatusTooManyRequests,
				e,
			).MarshalJSON()
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(reported))
		})
	}
}

// A response of the Responses API that failed arrives with HTTP 200, with its
// error or with none. The handlers of the other formats report the failure in
// place of converting the response into an answer with no content.
func TestNonStreamHandlersReportFailedResponse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		body   string
		openai string
		claude string
		gemini string
	}{
		{
			name:   "failed with its error",
			body:   `{"id":"resp_1","object":"response","status":"failed","error":{"code":"server_error","message":"boom"},"output":[]}`,
			openai: `{"error":{"code":"server_error","message":"boom","type":"upstream_error"}}`,
			claude: `{"type":"error","error":{"type":"upstream_error","message":"boom"}}`,
			gemini: `{"error":{"code":502,"message":"boom","status":"upstream_error"}}`,
		},
		{
			name:   "failed with an error that has no message",
			body:   `{"id":"resp_1","object":"response","status":"failed","error":{"code":"server_error"},"output":[]}`,
			openai: `{"error":{"code":"server_error","message":"upstream response failed","type":"upstream_error"}}`,
			claude: `{"type":"error","error":{"type":"upstream_error","message":"upstream response failed"}}`,
			gemini: `{"error":{"code":502,"message":"upstream response failed","status":"upstream_error"}}`,
		},
		{
			name:   "failed with no error",
			body:   `{"id":"resp_1","object":"response","status":"failed","output":[]}`,
			openai: `{"error":{"code":"bad_response","message":"upstream response failed","type":"upstream_error"}}`,
			claude: `{"type":"error","error":{"type":"upstream_error","message":"upstream response failed"}}`,
			gemini: `{"error":{"code":502,"message":"upstream response failed","status":"upstream_error"}}`,
		},
		{
			name:   "an error of the API in a response with HTTP 200",
			body:   `{"error":{"message":"bad","type":"invalid_request_error"}}`,
			openai: `{"error":{"code":"bad_response","message":"bad","type":"upstream_error"}}`,
			claude: `{"type":"error","error":{"type":"upstream_error","message":"bad"}}`,
			gemini: `{"error":{"code":502,"message":"bad","status":"upstream_error"}}`,
		},
	}

	for format, handler := range map[string]responseHandler{
		"openai": openai.ConvertResponsesToChatCompletionResponse,
		"claude": openai.ConvertResponsesToClaudeResponse,
		"gemini": openai.ConvertResponsesToGeminiResponse,
	} {
		for _, tc := range cases {
			expected := map[string]string{
				"openai": tc.openai,
				"claude": tc.claude,
				"gemini": tc.gemini,
			}

			t.Run(tc.name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{Mode: mode.Responses, OriginModel: "m", ActualModel: "m"}

				w, result, err := serveResponse(t, handler, mt, http.StatusOK, tc.body)

				require.NotNil(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())

				body, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, expected[format], string(body))

				// An error is not billed, and nothing was sent, so that the relay
				// can retry the request.
				assert.Zero(t, result.Usage.TotalTokens)
				assert.Empty(t, w.Body.String())
			})
		}
	}
}
