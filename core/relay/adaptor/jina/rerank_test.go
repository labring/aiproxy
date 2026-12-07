package jina_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/jina"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func forwardJinaRerankResponse(
	t *testing.T,
	body string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	m := meta.NewMeta(
		nil,
		mode.Rerank,
		"jina-reranker-v2-base-multilingual",
		coremodel.ModelConfig{},
	)
	_, err := jina.RerankHandler(m, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	return w, err
}

func TestRerankHandlerConvertsResponse(t *testing.T) {
	t.Parallel()

	w, err := forwardJinaRerankResponse(
		t,
		`{"model":"jina-reranker-v2-base-multilingual","usage":{"prompt_tokens":5,"total_token_count":5},"results":[{"index":0,"relevance_score":0.5}]}`,
	)
	require.NoError(t, err)

	assert.Contains(t, w.Body.String(), `"model":"jina-reranker-v2-base-multilingual"`)
	assert.Contains(t, w.Body.String(), `"meta":{"tokens":`)
	assert.NotContains(t, w.Body.String(), `"usage"`)
}

// A response whose syntax error lies behind the fields read first used to
// crash the handler: the body is read lazily, so the error only surfaced when
// the response was edited.
func TestRerankHandlerRejectsMalformedResponse(t *testing.T) {
	t.Parallel()

	w, err := forwardJinaRerankResponse(
		t,
		`{"usage":{"total_token_count":5},"results":[{"index":0}],`+"\x01"+`:1}`,
	)

	require.NotNil(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())
	assert.Empty(t, w.Body.String())
}
