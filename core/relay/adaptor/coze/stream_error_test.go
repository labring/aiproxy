package coze_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/coze"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runCozeStream(t *testing.T, body string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	_, err := coze.StreamHandler(
		&meta.Meta{OriginModel: "coze-bot", ActualModel: "coze-bot"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)

	return recorder, err
}

func TestStreamHandler_ErrorAfterOutput(t *testing.T) {
	body := `data:{"event":"message","message":{"role":"assistant","type":"answer","content":"Hel","content_type":"text"},"is_finish":false,"index":0,"conversation_id":"c1"}

data:{"event":"error","error_information":{"code":700007,"msg":"Bot quota exceeded"}}

`

	recorder, err := runCozeStream(t, body)
	require.NoError(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(t, output, `"message":"Bot quota exceeded"`)
	assert.NotContains(t, output, "[DONE]")
}

func TestStreamHandler_ErrorBeforeOutput(t *testing.T) {
	body := `data:{"event":"error","error_information":{"code":700007,"msg":"Bot quota exceeded"}}

`

	recorder, err := runCozeStream(t, body)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Bot quota exceeded")
	assert.Empty(t, recorder.Body.String())
}
