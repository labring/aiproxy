package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const embeddingsResponseBody = `{"object": "list", "data": [{"object": "embedding", "index": 0, "embedding": [0.1, -0.2]}], "model": "text-embedding-3-small", "usage": {"prompt_tokens": 5, "total_tokens": 5}}`

func forwardEmbeddingsResponse(
	t *testing.T,
	mt *meta.Meta,
	preHandler openai.PreHandler,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/embeddings",
		nil,
	)

	result, err := openai.EmbeddingsHandler(mt, c, resp, preHandler)
	require.Nil(t, err)

	return w, result
}

func TestEmbeddingsHandlerForwardsResponseWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	w, result := forwardEmbeddingsResponse(t,
		&meta.Meta{OriginModel: "text-embedding-3-small", ActualModel: "text-embedding-3-small"},
		nil,
		embeddingsResponseBody,
	)

	assert.Equal(t, embeddingsResponseBody, w.Body.String())
	assert.Equal(t, strconv.Itoa(len(embeddingsResponseBody)), w.Header().Get("Content-Length"))
	assert.EqualValues(t, 5, result.Usage.InputTokens)
}

func TestEmbeddingsHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w, _ := forwardEmbeddingsResponse(t,
		&meta.Meta{OriginModel: "text-embedding-3-large", ActualModel: "text-embedding-3-small"},
		nil,
		embeddingsResponseBody,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "text-embedding-3-large", response["model"])
	assert.NotContains(t, w.Body.String(), "text-embedding-3-small")
	assert.Len(t, response["data"], 1)
}

func TestEmbeddingsHandlerAddsUsageWhenUpstreamOmitsIt(t *testing.T) {
	t.Parallel()

	body := `{"object": "list", "data": [{"object": "embedding", "index": 0, "embedding": [0.1, -0.2]}], "model": "text-embedding-3-small"}`

	w, result := forwardEmbeddingsResponse(t,
		&meta.Meta{
			OriginModel:  "text-embedding-3-small",
			ActualModel:  "text-embedding-3-small",
			RequestUsage: model.Usage{InputTokens: 7},
		},
		nil,
		body,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "text-embedding-3-small", response["model"])
	assert.EqualValues(t, 7, responseUsage(t, response)["prompt_tokens"])
	assert.EqualValues(t, 7, result.Usage.TotalTokens)
}

func TestEmbeddingsHandlerForwardsResponseWhenPreHandlerReportsNoChange(t *testing.T) {
	t.Parallel()

	w, _ := forwardEmbeddingsResponse(t,
		&meta.Meta{OriginModel: "text-embedding-3-small", ActualModel: "text-embedding-3-small"},
		func(_ *meta.Meta, _ *ast.Node) (bool, error) {
			return false, nil
		},
		embeddingsResponseBody,
	)

	assert.Equal(t, embeddingsResponseBody, w.Body.String())
}

func TestEmbeddingsHandlerReserializesResponseWhenPreHandlerReportsChange(t *testing.T) {
	t.Parallel()

	preHandler := func(_ *meta.Meta, node *ast.Node) (bool, error) {
		_, err := node.GetByPath("data", 0).Set("object", ast.NewString("rewritten"))

		return err == nil, err
	}

	w, _ := forwardEmbeddingsResponse(t,
		&meta.Meta{OriginModel: "text-embedding-3-small", ActualModel: "text-embedding-3-small"},
		preHandler,
		embeddingsResponseBody,
	)

	response := decodeResponse(t, w.Body.String())

	data, ok := response["data"].([]any)
	require.True(t, ok)
	require.Len(t, data, 1)

	item, ok := data[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "rewritten", item["object"])
}
