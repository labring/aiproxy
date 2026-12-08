package jina_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/jina"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A response of the upstream that failed is reported with its status as the
// failure of the upstream when its body names no detail.
func TestErrorHandlerReportsFailedResponseItCannotRead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "no body",
			statusCode: http.StatusBadGateway,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error"}}`,
		},
		{
			name:       "the page of a gateway",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
		},
		{
			name:       "an error in the format of the OpenAI API",
			statusCode: http.StatusUnauthorized,
			body:       `{"error":{"message":"no key","type":"authentication_error"}}`,
			want:       `{"error":{"code":"bad_response","message":"{\"error\":{\"message\":\"no key\",\"type\":\"authentication_error\"}}","type":"upstream_error"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := jina.ErrorHandler(&http.Response{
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

// The message and the type the upstream names in detail are kept, for a
// message and for the errors of a validation.
func TestErrorHandlerReportsTheDetailOfTheError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "a message",
			statusCode: http.StatusBadRequest,
			body:       `{"detail":"Input should be a valid string"}`,
			want:       `{"error":{"code":400,"message":"Input should be a valid string","type":"upstream_error"}}`,
		},
		{
			name:       "the errors of a validation",
			statusCode: http.StatusUnprocessableEntity,
			body:       `{"detail":[{"loc":["body","documents",0],"msg":"Input should be a valid string","type":"string_type"}]}`,
			want:       `{"error":{"code":422,"message":"Input should be a valid string","type":"string_type"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := jina.ErrorHandler(&http.Response{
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
