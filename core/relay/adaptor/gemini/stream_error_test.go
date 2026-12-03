package gemini_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

const geminiStreamErrorChunk = `data: {"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}

`

func runGeminiStream(
	t *testing.T,
	stream string,
) (*httptest.ResponseRecorder, error) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := gemini.StreamHandler(
		&meta.Meta{Mode: mode.ChatCompletions, OriginModel: "gemini-2.5-pro"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(stream)),
		},
	)
	if err != nil {
		return recorder, err
	}

	return recorder, nil
}

func TestStreamHandlerForwardsMidStreamError(t *testing.T) {
	stream := `data: {"candidates":[{"content":{"parts":[{"text":"Hello"}]}}]}

` + geminiStreamErrorChunk

	recorder, err := runGeminiStream(t, stream)
	require.NoError(t, err)

	body := recorder.Body.String()
	require.Contains(t, body, "Hello")
	require.Contains(t, body, "The model is overloaded")
	require.NotContains(t, body, "[DONE]")
}

func TestStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	recorder, err := runGeminiStream(t, geminiStreamErrorChunk)
	require.Error(t, err)

	var apiErr adaptor.Error
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode())
	require.Contains(t, err.Error(), "The model is overloaded")
	require.Empty(t, recorder.Body.String())
}
