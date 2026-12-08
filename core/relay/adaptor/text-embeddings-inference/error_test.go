package textembeddingsinference_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	textembeddingsinference "github.com/labring/aiproxy/core/relay/adaptor/text-embeddings-inference"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A response of the upstream that failed is reported with its status as the
// failure of the upstream, whatever its body: its error, a body of another
// format, or none at all.
func TestAdaptorReportsFailedResponse(t *testing.T) {
	t.Parallel()

	type failedResponse struct {
		name       string
		statusCode int
		body       string
		want       string
	}

	const (
		upstreamError  = `{"error":{"code":"Validation","message":"the input is invalid","type":"upstream_error"}}`
		openAIError    = `{"error":{"code":"bad_response","message":"{\"error\":{\"message\":\"bad\",\"type\":\"invalid_request_error\"}}","type":"upstream_error"}}`
		gatewayPage    = `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`
		noBody         = `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error"}}`
		badRequestBody = `{"error":{"message":"bad","type":"invalid_request_error"}}`
	)

	for m, cases := range map[mode.Mode][]failedResponse{
		mode.Rerank: {
			{
				name:       "the error of the upstream",
				statusCode: http.StatusBadRequest,
				body:       `{"error":"the input is invalid","error_type":"Validation"}`,
				want:       upstreamError,
			},
			{
				name:       "an error in the format of the OpenAI API",
				statusCode: http.StatusBadRequest,
				body:       badRequestBody,
				want:       openAIError,
			},
			{
				name:       "the page of a gateway",
				statusCode: http.StatusBadGateway,
				body:       "<html><body>502 Bad Gateway</body></html>",
				want:       gatewayPage,
			},
			{
				name:       "no body",
				statusCode: http.StatusBadGateway,
				want:       noBody,
			},
		},
		mode.Embeddings: {
			{
				name:       "the error of the upstream",
				statusCode: http.StatusBadRequest,
				body:       `{"message":"the input is invalid","type":"Validation"}`,
				want:       upstreamError,
			},
			{
				name:       "the page of a gateway",
				statusCode: http.StatusBadGateway,
				body:       "<html><body>502 Bad Gateway</body></html>",
				want:       gatewayPage,
			},
			{
				name:       "no body",
				statusCode: http.StatusBadGateway,
				want:       noBody,
			},
		},
	} {
		for _, tc := range cases {
			t.Run(m.String()+" with "+tc.name, func(t *testing.T) {
				t.Parallel()

				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

				mt := meta.NewMeta(nil, m, "bge-base", model.ModelConfig{})

				_, err := (&textembeddingsinference.Adaptor{}).DoResponse(
					mt,
					nil,
					c,
					&http.Response{
						StatusCode: tc.statusCode,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(tc.body)),
					},
				)
				require.NotNil(t, err)
				assert.Equal(t, tc.statusCode, err.StatusCode())

				reported, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, tc.want, string(reported))

				assert.Empty(t, recorder.Body.String())
			})
		}
	}
}
