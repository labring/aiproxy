//nolint:testpackage
package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRewriteRequest(t *testing.T, body string) (*http.Request, []byte) {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)

	original, err := common.GetRequestBodyReusable(req)
	require.NoError(t, err)

	return req, original
}

func readResultBody(t *testing.T, body io.Reader) string {
	t.Helper()

	data, err := io.ReadAll(body)
	require.NoError(t, err)

	return string(data)
}

// A request whose model already names the upstream model, that carries no
// tools, and whose stream needs no patching leaves as the body it came in,
// with its formatting untouched.
func TestConvertChatCompletionsRequestKeepsUnchangedRequest(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	body := `{ "model": "gpt-4o", "messages": [ {"role": "user", "content": "hi"} ], "stream": false }`
	req, original := newRewriteRequest(t, body)
	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	assert.Equal(t, string(original), readResultBody(t, result.Body))
	assert.Equal(t, "application/json", result.Header.Get("Content-Type"))
	assert.Equal(t, strconv.Itoa(len(original)), result.Header.Get("Content-Length"))
}

// Every change the conversion makes sends the request through the marshal:
// a mapped model, a model the request omits, tools with a required field to
// clean, and a stream without its usage options.
func TestConvertChatCompletionsRequestRewritesChangedRequests(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o-2024-11-20"}

	req, _ := newRewriteRequest(
		t,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
	)
	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"model":"gpt-4o-2024-11-20"`)

	req, _ = newRewriteRequest(t, `{"messages":[{"role":"user","content":"hi"}]}`)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"model":"gpt-4o-2024-11-20"`)

	req, _ = newRewriteRequest(
		t,
		`{"model":"gpt-4o","messages":[],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","required":[]}}}]}`,
	)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.NotContains(t, readResultBody(t, result.Body), `"required"`)

	req, _ = newRewriteRequest(t, `{"model":"gpt-4o","messages":[],"stream":true}`)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"include_usage":true`)

	// A stream that carries its options already leaves as it came in.
	with := `{"model":"gpt-4o-2024-11-20","messages":[],"stream":true,"stream_options":{"include_usage":true}}`
	req, _ = newRewriteRequest(t, with)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Equal(t, with, readResultBody(t, result.Body))

	// A stream whose usage options are null leaves patched.
	nullOptions := `{"model":"gpt-4o","messages":[],"stream":true,"stream_options":{"include_usage":null}}`
	req, _ = newRewriteRequest(t, nullOptions)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"include_usage":true`)
}

// The failures of a parsed request are the failures of an unchanged one:
// a stream flag that is not a boolean, and stream options that are not an
// object.
func TestConvertChatCompletionsRequestKeepsFailures(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, _ := newRewriteRequest(t, `{"model":"gpt-4o","messages":[],"stream":"yes"}`)
	_, err := ConvertChatCompletionsRequest(m, req, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream is not a boolean")

	req, _ = newRewriteRequest(
		t,
		`{"model":"gpt-4o","messages":[],"stream":true,"stream_options":[]}`,
	)
	_, err = ConvertChatCompletionsRequest(m, req, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream_options is not an object")
}

// The effort patch reports what it touched: a request without an effort,
// and a request whose effort already names what the model maps it to,
// leave as they came in; only a request that carries an effort to rewrite
// goes through the marshal.
func TestConvertChatCompletionsRequestRewritesPatchedRequests(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	without := `{ "model": "gpt-4o", "messages": [], "stream": false }`
	req, original := newRewriteRequest(t, without)
	result, err := ConvertChatCompletionsRequest(m, req, false, PatchOpenAIReasoningEffort(m))
	require.NoError(t, err)
	assert.Equal(t, string(original), readResultBody(t, result.Body))

	same := `{ "model": "gpt-4o", "messages": [], "stream": false, "reasoning_effort": "low" }`
	req, original = newRewriteRequest(t, same)
	result, err = ConvertChatCompletionsRequest(m, req, false, PatchOpenAIReasoningEffort(m))
	require.NoError(t, err)
	assert.Equal(t, string(original), readResultBody(t, result.Body))

	// A model with its own effort ladder maps the effort to another name,
	// so the rewrite happens.
	mapped := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "o1-mini"}
	with := `{ "model": "gpt-4o", "messages": [], "stream": false, "reasoning_effort": "medium" }`
	req, _ = newRewriteRequest(t, with)
	result, err = ConvertChatCompletionsRequest(
		mapped,
		req,
		false,
		PatchOpenAIReasoningEffort(mapped),
	)
	require.NoError(t, err)

	marshaled := readResultBody(t, result.Body)
	assert.NotEqual(t, with, marshaled)
	assert.Contains(t, marshaled, `"reasoning_effort"`)
}

// A response creation request whose input carries no items and whose model
// needs no mapping leaves as it came in, and still marks the meta when its
// body mentions the image generation tool. An effort that the model maps
// sends the request through the marshal.
func TestConvertResponseRequestKeepsUnchangedRequest(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5"}

	with := `{ "model": "gpt-5", "input": "draw a cat", "tools": [{"type": "image_generation"}] }`
	req, original := newRewriteRequest(t, with)
	result, err := ConvertResponseRequest(m, req)
	require.NoError(t, err)
	assert.Equal(t, string(original), readResultBody(t, result.Body))
	assert.True(t, m.GetBool(metaOpenAIResponsesImageGeneration))

	items := `{"model":"gpt-5","input":[{"role":"system","content":"be nice"},{"role":"user","content":"hi"}]}`
	req, _ = newRewriteRequest(t, items)
	result, err = ConvertResponseRequest(m, req)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"role":"developer"`)

	mapped := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5.1"}
	req, _ = newRewriteRequest(t, with)
	result, err = ConvertResponseRequest(mapped, req)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"model":"gpt-5.1"`)
}

// The completions and embeddings conversions leave a request that only
// names its model as it came in, and rewrite one that needs the mapping.
func TestConvertCompletionsAndEmbeddingsRequestConditionalRewrite(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	completionsUnchanged := &meta.Meta{
		OriginModel: "gpt-3.5-turbo-instruct",
		ActualModel: "gpt-3.5-turbo-instruct",
	}
	completionsMapped := &meta.Meta{
		OriginModel: "gpt-3.5-turbo-instruct",
		ActualModel: "gpt-3.5-turbo-instruct-0914",
	}

	body := `{"model":"gpt-3.5-turbo-instruct","prompt":"hello world"}`

	req, original := newRewriteRequest(t, body)
	result, err := ConvertCompletionsRequest(completionsUnchanged, req)
	require.NoError(t, err)
	assert.Equal(t, string(original), readResultBody(t, result.Body))

	req, _ = newRewriteRequest(t, body)
	result, err = ConvertCompletionsRequest(completionsMapped, req)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"model":"gpt-3.5-turbo-instruct-0914"`)

	embeddingsUnchanged := &meta.Meta{
		OriginModel: "text-embedding-3-small",
		ActualModel: "text-embedding-3-small",
	}
	embeddingsMapped := &meta.Meta{
		OriginModel: "text-embedding-3-small",
		ActualModel: "text-embedding-3-small-0914",
	}

	embeddingBody := `{"model":"text-embedding-3-small","input":["hello","world"]}`
	req, original = newRewriteRequest(t, embeddingBody)
	result, err = ConvertEmbeddingsRequest(embeddingsUnchanged, req, false)
	require.NoError(t, err)
	assert.Equal(t, string(original), readResultBody(t, result.Body))

	req, _ = newRewriteRequest(t, embeddingBody)
	result, err = ConvertEmbeddingsRequest(embeddingsMapped, req, false)
	require.NoError(t, err)
	assert.Contains(t, readResultBody(t, result.Body), `"model":"text-embedding-3-small-0914"`)
}
