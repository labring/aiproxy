package gemini_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func forwardNativeResponse(
	t *testing.T,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := gemini.NativeHandler(
		&meta.Meta{OriginModel: "gemini-2.5-flash"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Nil(t, err)

	return w, result
}

func TestNativeHandlerForwardsResponseAsReceived(t *testing.T) {
	t.Parallel()

	// The body carries spaces between its members and fields that
	// GeminiChatResponse does not declare.
	const body = `{"candidates": [{"content": {"role": "model", "parts": [{"text": "hi"}]}, "finishReason": "STOP", "citationMetadata": {"citationSources": [{"startIndex": 0, "endIndex": 2}]}}], "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 2, "totalTokenCount": 12}, "modelVersion": "gemini-2.5-flash", "responseId": "resp-1"}`

	w, result := forwardNativeResponse(t, body)

	assert.Equal(t, body, w.Body.String())
	assert.Equal(t, strconv.Itoa(len(body)), w.Header().Get("Content-Length"))
	assert.EqualValues(t, 10, result.Usage.InputTokens)
	assert.EqualValues(t, 2, result.Usage.OutputTokens)
}

func TestNativeHandlerCountsGroundingSearches(t *testing.T) {
	t.Parallel()

	const (
		grounded = `{"content":{"role":"model","parts":[{"text":"hi"}]},"groundingMetadata":` +
			`{"webSearchQueries":["a","b"],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":2}}]}}`
		usage = `"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}`
	)

	for name, tt := range map[string]struct {
		version string
		want    int64
	}{
		"one grounding per candidate": {
			version: "gemini-2.5-flash",
			want:    1,
		},
		"one per query on Gemini 3": {
			version: "gemini-3-pro-preview",
			want:    2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := `{"candidates":[` + grounded + `],` + usage + `,"modelVersion":"` + tt.version + `"}`
			_, result := forwardNativeResponse(t, body)

			assert.EqualValues(t, tt.want, result.Usage.WebSearchCount)
		})
	}
}

func TestNativeHandlerRejectsInvalidResponse(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	_, err := gemini.NativeHandler(
		&meta.Meta{OriginModel: "gemini-2.5-flash"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"candidates": [`)),
		},
	)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())
	assert.Empty(t, w.Body.String())
}
