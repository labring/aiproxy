//nolint:testpackage
package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forwardHandlerStream runs a stream handler against upstream chunks.
func forwardHandlerStream(
	t *testing.T,
	handler responseHandler,
	mt *meta.Meta,
	chunks ...string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	body := strings.Join(append(chunks, "", "data: [DONE]", ""), "\n\n")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	})
	require.Nil(t, err)

	return w, result
}

// A null choice carries nothing to convert, so the handlers that convert an
// OpenAI response to Claude or Gemini skip it instead of dereferencing it.
func TestClaudeHandlersSkipNullChoice(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "m",
		ActualModel:  "m",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	w, result, err := forwardUpstreamResponse(
		t,
		ClaudeHandler,
		mt,
		`{"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"message":{"role":"assistant","content":"hi"},`+
			`"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
	)
	require.Nil(t, err)
	assert.Contains(t, w.Body.String(), `"text":"hi"`)
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)

	w, result = forwardHandlerStream(
		t,
		ClaudeStreamHandler,
		mt,
		`data: {"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"delta":{"content":"hi"}}]}`,
		`data: {"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"delta":{},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
	)
	assert.Contains(t, w.Body.String(), `"type":"text_delta","text":"hi"`)
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
}

func TestGeminiHandlerSkipsNullChoice(t *testing.T) {
	t.Parallel()

	w, result, err := forwardUpstreamResponse(
		t,
		GeminiHandler,
		&meta.Meta{OriginModel: "m", ActualModel: "m"},
		`{"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"message":{"role":"assistant","content":"hi"},`+
			`"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
	)
	require.Nil(t, err)
	assert.JSONEq(
		t,
		`{"modelVersion":"m","candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},`+
			`"finishReason":"STOP","index":0}],`+
			`"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1,"totalTokenCount":4,`+
			`"promptTokensDetails":null}}`,
		w.Body.String(),
	)
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
}

func TestGeminiStreamHandlerSkipsNullChoice(t *testing.T) {
	t.Parallel()

	w, result := forwardHandlerStream(
		t,
		GeminiStreamHandler,
		&meta.Meta{OriginModel: "m", ActualModel: "m", RequestUsage: model.Usage{InputTokens: 7}},
		`data: {"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"delta":{"content":"hi"}}]}`,
		`data: {"id":"chatcmpl-1","model":"m","choices":[null,{"index":0,"delta":{},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
	)

	assert.Contains(t, w.Body.String(), `"text":"hi"`)
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
}

// A null image is forwarded as received: it is neither counted nor fetched.
func TestImagesHandlerSkipsNullData(t *testing.T) {
	t.Parallel()

	mt := meta.NewMeta(nil, mode.ImagesGenerations, "m", model.ModelConfig{})
	mt.Set(MetaResponseFormat, "b64_json")

	w, result, err := forwardUpstreamResponse(
		t,
		ImagesHandler,
		mt,
		`{"created":1,"data":[null,{"b64_json":"aGk="}]}`,
	)
	require.Nil(t, err)
	assert.JSONEq(
		t,
		`{"created":1,"data":[null,{"b64_json":"aGk="}],"usage":null}`,
		w.Body.String(),
	)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
}
