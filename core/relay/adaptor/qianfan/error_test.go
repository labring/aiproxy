//nolint:testpackage
package qianfan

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

// A response of the upstream that failed is reported with its status, in the
// format of the request.
func TestAdaptorReportsErrorInTheFormatOfTheRequest(t *testing.T) {
	for format, tc := range map[string]struct {
		mode mode.Mode
		want string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			want: `{"error":{"code":"invalid_api_key","message":"no key","type":"authentication_error"}}`,
		},
		"claude": {
			mode: mode.Anthropic,
			want: `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			want: `{"error":{"code":401,"message":"no key","status":"UNAUTHENTICATED"}}`,
		},
	} {
		t.Run(format, func(t *testing.T) {
			m := meta.NewMeta(nil, tc.mode, "ernie-4.5", coremodel.ModelConfig{})

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			_, err := (&Adaptor{}).DoResponse(m, nil, c, &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     http.Header{},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"no key","type":"authentication_error","code":"invalid_api_key"}}`,
				)),
			})
			require.NotNil(t, err)
			assert.Equal(t, http.StatusUnauthorized, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}
