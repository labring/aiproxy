package gemini_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddingHandlerKeepsBatchIndex(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/embeddings",
		nil,
	)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body: io.NopCloser(strings.NewReader(
			`{"embeddings":[{"values":[0.1]},{"values":[0.2]},{"values":[0.3]}]}`,
		)),
	}

	_, handlerErr := gemini.EmbeddingHandler(
		&meta.Meta{OriginModel: "gemini-embedding-001"},
		c,
		resp,
	)
	require.Nil(t, handlerErr)

	var response relaymodel.EmbeddingResponse
	require.NoError(t, sonic.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Data, 3)

	for i, item := range response.Data {
		assert.Equal(t, i, item.Index)
		assert.InDelta(t, 0.1*float64(i+1), item.Embedding[0], 1e-9)
	}
}

func TestConvertEmbeddingRequestForwardsDimensions(t *testing.T) {
	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/embeddings",
		strings.NewReader(`{"model":"gemini-embedding-001","input":["a","b"],"dimensions":768}`),
	)

	result, err := gemini.ConvertEmbeddingRequest(
		&meta.Meta{ActualModel: "gemini-embedding-001"},
		req,
	)
	require.NoError(t, err)

	body, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var got gemini.BatchEmbeddingRequest
	require.NoError(t, sonic.Unmarshal(body, &got))
	require.Len(t, got.Requests, 2)

	for _, r := range got.Requests {
		assert.Equal(t, 768, r.OutputDimensionality)
	}
}

// A request without dimensions must not send the field, so that the model
// default applies.
func TestConvertEmbeddingRequestOmitsDimensionsWhenAbsent(t *testing.T) {
	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/embeddings",
		strings.NewReader(`{"model":"gemini-embedding-001","input":"a"}`),
	)

	result, err := gemini.ConvertEmbeddingRequest(
		&meta.Meta{ActualModel: "gemini-embedding-001"},
		req,
	)
	require.NoError(t, err)

	body, err := io.ReadAll(result.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "outputDimensionality")
}
