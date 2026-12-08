package ollama_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/ollama"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runBrokenStream(t *testing.T, received string) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()

	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	m := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeOllama},
		mode.ChatCompletions,
		"test-model",
		model.ModelConfig{},
	)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(io.MultiReader(
			strings.NewReader(received),
			iotest.ErrReader(io.ErrUnexpectedEOF),
		)),
	}

	_, relayErr := ollama.StreamHandler(m, c, resp)

	return recorder, relayErr
}

func TestStreamHandlerReturnsReadErrorBeforeOutput(t *testing.T) {
	recorder, err := runBrokenStream(t, "")

	require.Error(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Empty(t, recorder.Body.String())
}

func TestStreamHandlerForwardsReadErrorAfterOutput(t *testing.T) {
	recorder, err := runBrokenStream(
		t,
		`{"model":"llama3","message":{"role":"assistant","content":"Hel"},"done":false}`+"\n",
	)

	require.Nil(t, err)

	body := recorder.Body.String()
	assert.Contains(t, body, "Hel")
	assert.Contains(t, body, `data: {"error":{`)
	assert.Contains(t, body, io.ErrUnexpectedEOF.Error())
	assert.NotContains(t, body, "[DONE]")
}

func TestStreamHandlerIgnoresReadErrorAfterFinalChunk(t *testing.T) {
	recorder, err := runBrokenStream(
		t,
		`{"model":"llama3","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`+"\n",
	)

	require.Nil(t, err)

	body := recorder.Body.String()
	assert.NotContains(t, body, `"error"`)
	assert.Contains(t, body, "[DONE]")
}
