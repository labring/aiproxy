//nolint:testpackage
package ali

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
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
			name:       "an error without a type",
			statusCode: http.StatusBadRequest,
			body:       `{"error":{"message":"bad","code":"InvalidParameter"}}`,
			want:       `{"error":{"code":"InvalidParameter","message":"bad","type":"upstream_error"}}`,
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

// An error the upstream sends with HTTP 200 in place of the results of the
// rerank is reported as one, so that the relay retries the request.
func TestRerankHandlerReportsErrorWithHTTP200(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		`{"code":"InvalidParameter","message":"document is empty","request_id":"req-1"}`: `{"error":{"code":"InvalidParameter","message":"document is empty","type":"upstream_error"}}`,
		`{"error":{"message":"bad","code":"x","type":"invalid_request_error"}}`:          `{"error":{"code":"x","message":"bad","type":"invalid_request_error"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			m := meta.NewMeta(nil, mode.Rerank, "gte-rerank", coremodel.ModelConfig{})
			m.RequestUsage.InputTokens = 7

			result, err := RerankHandler(m, c, &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(name)),
			})
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, want, string(reported))

			assert.Zero(t, result.Usage.TotalTokens)
			assert.Empty(t, recorder.Body.String())
		})
	}
}
