package textembeddingsinference_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	textembeddingsinference "github.com/labring/aiproxy/core/relay/adaptor/text-embeddings-inference"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConvertRerankRequestSuccess tests the successful conversion of a rerank request
func TestConvertRerankRequestSuccess(t *testing.T) {
	t.Parallel()
	// Create mock request body
	requestBody := map[string]any{
		"model": "original-model",
		"documents": []string{
			"This is document 1",
			"This is document 2",
		},
		"query": "Find relevant documents",
	}

	jsonBody, err := sonic.Marshal(requestBody)
	require.NoError(t, err)

	// Create mock HTTP request with context
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/rerank",
		bytes.NewReader(jsonBody),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	// Create mock meta
	testMeta := &meta.Meta{
		ActualModel: "text-embeddings-model",
	}

	// Call the function under test
	result, err := textembeddingsinference.ConvertRerankRequest(testMeta, req)

	// Assert no error
	require.NoError(t, err)

	// Read the transformed body
	bodyBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	// Parse the body back to verify the transformation
	var transformedBody map[string]any

	err = sonic.Unmarshal(bodyBytes, &transformedBody)
	require.NoError(t, err)

	// Verify the model was replaced
	assert.Equal(t, "text-embeddings-model", transformedBody["model"])

	// Verify documents was renamed to texts
	assert.NotContains(t, transformedBody, "documents")

	// Verify texts contains the documents content
	textsArray, ok := transformedBody["texts"].([]any)
	assert.True(t, ok, "texts should be an array")
	assert.Len(t, textsArray, 2)
	assert.Equal(t, "This is document 1", textsArray[0])
	assert.Equal(t, "This is document 2", textsArray[1])

	// Verify query remains unchanged
	assert.Equal(t, "Find relevant documents", transformedBody["query"])
}

// TestConvertRerankRequestMissingDocuments tests the error case when documents field is missing
func TestConvertRerankRequestMissingDocuments(t *testing.T) {
	t.Parallel()
	// Create mock request body without documents
	requestBody := map[string]any{
		"model": "original-model",
		"query": "Find relevant documents",
	}

	jsonBody, err := sonic.Marshal(requestBody)
	require.NoError(t, err)

	// Create mock HTTP request with context
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/rerank",
		bytes.NewReader(jsonBody),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	// Create mock meta
	testMeta := &meta.Meta{
		ActualModel: "text-embeddings-model",
	}

	// Call the function under test
	_, err = textembeddingsinference.ConvertRerankRequest(testMeta, req)

	// Assert error for missing documents
	require.Error(t, err)
	assert.Contains(t, err.Error(), "documents field not found")

	var relayErr adaptor.Error
	require.ErrorAs(t, err, &relayErr)
	assert.Equal(t, http.StatusBadRequest, relayErr.StatusCode())
}

// TestConvertRerankRequestInvalidJSON tests the error case when the request body contains invalid
// JSON
func TestConvertRerankRequestInvalidJSON(t *testing.T) {
	t.Parallel()
	// Create invalid JSON body
	invalidJSON := []byte(`{"model": "test", "documents": [`)

	// Create mock HTTP request with context
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/rerank",
		bytes.NewReader(invalidJSON),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	// Create mock meta
	testMeta := &meta.Meta{
		ActualModel: "text-embeddings-model",
	}

	// Call the function under test
	_, err = textembeddingsinference.ConvertRerankRequest(testMeta, req)

	// Assert error for invalid JSON
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse request body")
}

func TestRerankHandlerTopN(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		topN string
		want int
	}{
		{name: "top one", topN: `,"top_n":1`, want: 1},
		{name: "omitted", want: 2},
		{name: "above result count", topN: `,"top_n":3`, want: 2},
		{name: "zero", topN: `,"top_n":0`, want: 2},
		{name: "negative", topN: `,"top_n":-1`, want: 2},
		{name: "null", topN: `,"top_n":null`, want: 2},
		{name: "string", topN: `,"top_n":"1"`, want: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/rerank",
				strings.NewReader(
					`{"model":"tei","query":"query","documents":["first","second"],"return_documents":true`+
						tt.topN+`}`,
				),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			requestMeta := &meta.Meta{ActualModel: "tei", RequestID: "rerank-test"}
			requestMeta.RequestUsage.InputTokens = 7
			_, err := textembeddingsinference.ConvertRerankRequest(requestMeta, c.Request)
			require.NoError(t, err)

			result, relayErr := textembeddingsinference.RerankHandler(
				requestMeta,
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(
						`[{"index":1,"score":0.9,"text":"second"},{"index":0,"score":0.2,"text":"first"}]`,
					)),
				},
			)
			require.Nil(t, relayErr)
			require.Equal(t, http.StatusOK, recorder.Code)

			var response relaymodel.RerankResponse
			require.NoError(t, sonic.Unmarshal(recorder.Body.Bytes(), &response))
			require.Len(t, response.Results, tt.want)
			assert.Equal(t, &relaymodel.RerankResult{
				Index:          1,
				RelevanceScore: 0.9,
				Document:       &relaymodel.Document{Text: "second"},
			}, response.Results[0])
			assert.Equal(t, requestMeta.RequestID, response.ID)
			assert.Equal(t, &relaymodel.RerankMetaTokens{InputTokens: 7}, response.Meta.Tokens)
			assert.Equal(t, model.Usage{InputTokens: 7, TotalTokens: 7}, result.Usage)
		})
	}
}
