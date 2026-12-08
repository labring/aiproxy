//nolint:testpackage
package doubao

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A response of the upstream that failed is reported with its status as the
// failure of the upstream when its body names no error.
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
			want:       `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error","param":"502"}}`,
		},
		{
			name:       "the page of a gateway",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error","param":"502"}}`,
		},
		{
			name:       "a body that carries no error",
			statusCode: http.StatusInternalServerError,
			body:       `{}`,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 500","type":"upstream_error","param":"500"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := ErrorHandler(&http.Response{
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
