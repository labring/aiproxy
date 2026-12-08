package xai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/xai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetErrorWithBody(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
		reported   int
		want       string
	}{
		{
			name:       "the message of the error as a string, with its code",
			statusCode: http.StatusInternalServerError,
			body:       `{"code":"InternalError","error":"boom"}`,
			reported:   http.StatusInternalServerError,
			want:       `{"error":{"code":"InternalError","message":"boom","type":"upstream_error"}}`,
		},
		{
			name:       "an invalid key, named in a string",
			statusCode: http.StatusBadRequest,
			body:       `{"code":"Client specified an invalid argument","error":"Incorrect API key provided: sk-x"}`,
			reported:   http.StatusUnauthorized,
			want:       `{"error":{"code":"Client specified an invalid argument","message":"Incorrect API key provided: sk-x","type":"upstream_error"}}`,
		},
		{
			name:       "the object of the OpenAI API",
			statusCode: http.StatusUnauthorized,
			body:       `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`,
			reported:   http.StatusUnauthorized,
			want:       `{"error":{"code":"invalid_api_key","message":"Incorrect API key provided","type":"invalid_request_error"}}`,
		},
		{
			name:       "a page of a gateway",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			reported:   http.StatusBadGateway,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error","param":"502"}}`,
		},
		{
			name:       "an empty body",
			statusCode: http.StatusServiceUnavailable,
			reported:   http.StatusServiceUnavailable,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 503","type":"upstream_error","param":"503"}}`,
		},
		{
			name:       "a body that carries no error",
			statusCode: http.StatusInternalServerError,
			body:       `{}`,
			reported:   http.StatusInternalServerError,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 500","type":"upstream_error","param":"500"}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			statusCode, openAIError := xai.GetErrorWithBody(tc.statusCode, []byte(tc.body))

			assert.Equal(t, tc.reported, statusCode)

			reported, err := relaymodel.NewOpenAIError(statusCode, openAIError).MarshalJSON()
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(reported))
		})
	}
}

// A response of the upstream that failed is reported with its status, in the
// format of the request.
func TestAdaptorReportsErrorInTheFormatOfTheRequest(t *testing.T) {
	t.Parallel()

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

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			mt := meta.NewMeta(nil, tc.mode, "grok-4", model.ModelConfig{})

			_, err := (&xai.Adaptor{}).DoResponse(mt, nil, c, &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"slow down","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
				)),
			})
			require.NotNil(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}
