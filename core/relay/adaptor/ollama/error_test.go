package ollama_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/ollama"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A response of the upstream that failed is reported with its status as the
// failure of the upstream, whatever its body: its error, a body of another
// format, or none at all.
func TestErrorHandlerReportsFailedResponse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "the error of the upstream",
			statusCode: http.StatusNotFound,
			body:       `{"error":"model 'x' not found"}`,
			want:       `{"error":{"code":"bad_response","message":"model 'x' not found","type":"upstream_error"}}`,
		},
		{
			name:       "an error in the format of the OpenAI API",
			statusCode: http.StatusBadRequest,
			body:       `{"error":{"message":"bad","type":"invalid_request_error"}}`,
			want:       `{"error":{"code":"bad_response","message":"{\"error\":{\"message\":\"bad\",\"type\":\"invalid_request_error\"}}","type":"upstream_error"}}`,
		},
		{
			name:       "the page of a gateway",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
		},
		{
			name:       "no body",
			statusCode: http.StatusServiceUnavailable,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 503","type":"upstream_error"}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := ollama.ErrorHandler(&http.Response{
				StatusCode: tc.statusCode,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.NotNil(t, err)
			assert.Equal(t, tc.statusCode, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))
		})
	}
}
