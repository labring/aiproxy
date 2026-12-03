package coze_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/coze"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cozeStreamErrorEvent = `data:{"event":"error","error_information":{"code":700007,"msg":"Bot quota exceeded"}}

`

const cozeStreamTextEvent = `data:{"event":"message","message":{"role":"assistant","type":"answer","content":"Hel","content_type":"text"},"is_finish":false,"index":0,"conversation_id":"c1"}

`

const cozeStreamFunctionCallEvent = `data:{"event":"message","message":{"role":"assistant","type":"function_call","content":"{}","content_type":"text"},"is_finish":false,"index":0,"conversation_id":"c1"}

`

func runCozeStream(t *testing.T, body string) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()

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

func TestStreamHandlerForwardsErrorAfterOutput(t *testing.T) {
	recorder, err := runCozeStream(t, cozeStreamTextEvent+cozeStreamErrorEvent)

	require.NoError(t, err)

	output := recorder.Body.String()
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(
		t,
		output,
		`data: {"error":{"code":700007,"message":"Bot quota exceeded","type":"upstream_error"}}`,
	)
	assert.NotContains(t, output, "[DONE]")
}

func TestStreamHandlerReturnsErrorBeforeOutput(t *testing.T) {
	for name, body := range map[string]string{
		"error first":      cozeStreamErrorEvent,
		"skipped messages": cozeStreamFunctionCallEvent + cozeStreamErrorEvent,
	} {
		t.Run(name, func(t *testing.T) {
			recorder, err := runCozeStream(t, body)

			var apiErr adaptor.Error

			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode())
			assert.Contains(t, err.Error(), "Bot quota exceeded")
			assert.Empty(t, recorder.Body.String())
		})
	}
}

func TestStreamHandlerErrorWithoutInformation(t *testing.T) {
	recorder, err := runCozeStream(
		t, cozeStreamTextEvent+`data:{"event":"error"}`+"\n\n",
	)

	require.NoError(t, err)

	output := recorder.Body.String()
	assert.Contains(
		t,
		output,
		`"error":{"code":0,"message":"{\"event\":\"error\"}","type":"upstream_error"}`,
	)
	assert.NotContains(t, output, "[DONE]")
}
