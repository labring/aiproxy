//nolint:testpackage
package baidu

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func embeddingsTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/embeddings",
		nil,
	)

	return c, recorder
}

// The answer keeps what the upstream sent and gains the model and the object
// of the OpenAI shape, from one parse of the body.
func TestEmbeddingsHandlerRewritesTheEnvelope(t *testing.T) {
	c, recorder := embeddingsTestContext(t)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"id":"as-7","object":"list","created":1,"data":[{"object":"embedding","index":0,"embedding":[0.1,0.25,3]}],"usage":{"prompt_tokens":5,"total_tokens":5}}`,
		)),
	}

	result, handlerErr := EmbeddingsHandler(&meta.Meta{}, c, resp)
	require.Nil(t, handlerErr)
	assert.EqualValues(t, 5, result.Usage.InputTokens)

	out := recorder.Body.String()
	assert.Contains(t, out, `"model":""`)
	assert.Contains(t, out, `"object":"list"`)
	assert.Contains(t, out, `"embedding":[0.1,0.25,3]`)
	assert.NotContains(t, out, "error_code")
}

// A business error the body carries is reported with the status its code
// calls for.
func TestEmbeddingsHandlerReportsBusinessError(t *testing.T) {
	c, recorder := embeddingsTestContext(t)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"error_code":17,"error_msg":"Open api daily quota exceeded"}`,
		)),
	}

	_, handlerErr := EmbeddingsHandler(&meta.Meta{}, c, resp)
	require.NotNil(t, handlerErr)
	assert.Equal(t, http.StatusForbidden, handlerErr.StatusCode())
	assert.Empty(t, recorder.Body.String())
}
