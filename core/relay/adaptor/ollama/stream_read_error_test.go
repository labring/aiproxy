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

	return runStream(t, received, io.ErrUnexpectedEOF)
}

// runStream answers like an upstream that sends the body and then fails with
// readErr, when it is set.
func runStream(
	t *testing.T,
	received string,
	readErr error,
) (*httptest.ResponseRecorder, adaptor.Error) {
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

	var body io.Reader = strings.NewReader(received)
	if readErr != nil {
		body = io.MultiReader(body, iotest.ErrReader(readErr))
	}

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(body),
	}

	_, relayErr := ollama.StreamHandler(m, c, resp)

	return recorder, relayErr
}

func TestStreamHandlerReturnsErrorForStreamWithoutEvent(t *testing.T) {
	// An empty body, a comment and a done marker hold no event.
	for _, received := range []string{"", ": ping\n\n", "data: [DONE]\n\n"} {
		recorder, err := runStream(t, received, nil)

		require.Error(t, err)
		assert.Equal(t, http.StatusBadGateway, err.StatusCode())
		assert.Contains(t, err.Error(), "upstream returned an empty stream")
		assert.Empty(t, recorder.Body.String())
	}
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

func TestStreamHandlerForwardsCutStreamOnCleanEOF(t *testing.T) {
	recorder, err := runStream(
		t,
		`{"model":"llama3","message":{"role":"assistant","content":"Hel"},"done":false}`+"\n",
		nil,
	)

	require.Nil(t, err)

	body := recorder.Body.String()
	assert.Contains(t, body, "Hel")
	assert.Contains(t, body, `data: {"error":{`)
	assert.NotContains(t, body, "[DONE]")
}
