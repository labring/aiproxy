//nolint:testpackage
package baidu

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

// A response of the upstream that failed is reported with its status: the
// error it names with error_code, or else the body it sent, which the upstream
// wrote in another format or not at all.
func TestAdaptorReportsFailedResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for name, tc := range map[string]struct {
		mode       mode.Mode
		statusCode int
		body       string
		reported   int
		want       string
	}{
		"the error of the upstream": {
			mode:       mode.ChatCompletions,
			statusCode: http.StatusBadRequest,
			body:       `{"error_code":110,"error_msg":"Access token invalid or no longer valid"}`,
			reported:   http.StatusUnauthorized,
			want:       `{"error":{"code":"upstream_110","message":"Access token invalid or no longer valid","type":"upstream_error"}}`,
		},
		"the page of a gateway": {
			mode:       mode.ChatCompletions,
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			reported:   http.StatusBadGateway,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
		},
		"no body": {
			mode:       mode.Embeddings,
			statusCode: http.StatusBadGateway,
			reported:   http.StatusBadGateway,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error"}}`,
		},
		"an error in the format of the OpenAI API": {
			mode:       mode.Embeddings,
			statusCode: http.StatusUnauthorized,
			body:       `{"error":{"message":"no key","type":"authentication_error"}}`,
			reported:   http.StatusUnauthorized,
			want:       `{"error":{"code":"bad_response","message":"{\"error\":{\"message\":\"no key\",\"type\":\"authentication_error\"}}","type":"upstream_error"}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			m := meta.NewMeta(nil, tc.mode, "ernie-4.5", coremodel.ModelConfig{})

			_, err := (&Adaptor{}).DoResponse(m, nil, c, &http.Response{
				StatusCode: tc.statusCode,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.NotNil(t, err)
			assert.Equal(t, tc.reported, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}
