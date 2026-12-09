//nolint:testpackage
package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newPassthroughRequest(t *testing.T, body string) (*http.Request, []byte) {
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

func readConvertResultBody(t *testing.T, body io.Reader) []byte {
	t.Helper()

	data, err := io.ReadAll(body)
	require.NoError(t, err)

	return data
}

// A request the conversion wouldn't change passes through as the body it
// came in, with its formatting untouched.
func TestConvertChatCompletionsRequestPassesUnchangedRequestThrough(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	// The spaces and the member order are not what a re-marshal would
	// produce, which is how the test tells the paths apart.
	body := `{ "model": "gpt-4o", "messages": [ {"role": "user", "content": "hi"} ], "stream": false }`
	req, original := newPassthroughRequest(t, body)
	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	passed := readConvertResultBody(t, result.Body)
	assert.Equal(t, original, passed)
	assert.Equal(t, "application/json", result.Header.Get("Content-Type"))
	assert.Equal(t, strconv.Itoa(len(original)), result.Header.Get("Content-Length"))
}

// A conversion with a patch parses the request and applies the patch,
// whatever the request carries.
func TestConvertChatCompletionsRequestAppliesPatch(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	with := `{ "model": "gpt-4o", "messages": [], "stream": false, "reasoning_effort": "medium" }`
	req, _ := newPassthroughRequest(t, with)
	result, err := ConvertChatCompletionsRequest(m, req, false, PatchOpenAIReasoningEffort(m))
	require.NoError(t, err)

	parsed := readConvertResultBody(t, result.Body)
	assert.NotEqual(t, with, string(parsed))
	assert.Contains(t, string(parsed), `"reasoning_effort"`)
}

// The probe of the effort names the requests the patch would rewrite: a
// request without the member passes the conversion unchanged, a request
// with one is parsed, and a member that names no valid effort still goes
// through the conversion.
func TestRequestCarriesReasoningEffort(t *testing.T) {
	t.Parallel()

	without := `{ "model": "gpt-4o", "messages": [], "stream": false }`
	req, _ := newPassthroughRequest(t, without)
	assert.False(t, RequestCarriesReasoningEffort(req))

	with := `{ "model": "gpt-4o", "messages": [], "reasoning_effort": "medium" }`
	req, _ = newPassthroughRequest(t, with)
	assert.True(t, RequestCarriesReasoningEffort(req))

	invalid := `{ "model": "gpt-4o", "messages": [], "reasoning_effort": 42 }`
	req, _ = newPassthroughRequest(t, invalid)
	assert.True(t, RequestCarriesReasoningEffort(req))

	absentBody := `{ "model": "gpt-4o", "messages": [] }`
	req, _ = newPassthroughRequest(t, absentBody)
	assert.False(t, RequestCarriesReasoningEffort(req))
}

// A request whose model is mapped, or that carries no model at all, is
// parsed and carries the upstream model when it leaves.
func TestConvertChatCompletionsRequestMapsModel(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o-2024-11-20"}

	req, _ := newPassthroughRequest(
		t,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
	)
	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	parsed := readConvertResultBody(t, result.Body)
	assert.Contains(t, string(parsed), `"model":"gpt-4o-2024-11-20"`)

	req, _ = newPassthroughRequest(
		t,
		`{"messages":[{"role":"user","content":"hi"}]}`,
	)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	parsed = readConvertResultBody(t, result.Body)
	assert.Contains(t, string(parsed), `"model":"gpt-4o-2024-11-20"`)
}

// Tools are parsed: their parameters are cleaned, and the model is mapped.
func TestConvertChatCompletionsRequestParsesTools(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, _ := newPassthroughRequest(
		t,
		`{"model":"gpt-4o","messages":[],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","required":[]}}}]}`,
	)
	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	parsed := readConvertResultBody(t, result.Body)
	assert.NotContains(t, string(parsed), `"required"`)
}

// A stream that doesn't carry its usage options yet is parsed, and leaves
// with them.
func TestConvertChatCompletionsRequestPatchesStreamOptions(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, _ := newPassthroughRequest(
		t,
		`{"model":"gpt-4o","messages":[],"stream":true}`,
	)
	result, err := ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)

	parsed := readConvertResultBody(t, result.Body)
	assert.Contains(t, string(parsed), `"include_usage":true`)

	// A stream that carries its options already passes through.
	with := `{"model":"gpt-4o","messages":[],"stream":true,"stream_options":{"include_usage":true}}`
	req, original := newPassthroughRequest(t, with)
	result, err = ConvertChatCompletionsRequest(m, req, false)
	require.NoError(t, err)
	assert.Equal(t, original, readConvertResultBody(t, result.Body))

	// A stream whose options are not an object fails like before.
	req, _ = newPassthroughRequest(
		t,
		`{"model":"gpt-4o","messages":[],"stream":true,"stream_options":[]}`,
	)
	_, err = ConvertChatCompletionsRequest(m, req, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream_options is not an object")
}

// A stream flag that is not a boolean fails like a parsed request does.
func TestConvertChatCompletionsRequestRejectsNonBooleanStream(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, _ := newPassthroughRequest(
		t,
		`{"model":"gpt-4o","messages":[],"stream":"yes"}`,
	)
	_, err := ConvertChatCompletionsRequest(m, req, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream is not a boolean")
}

// A conversion with a patch never passes anything through, even when
// nothing else would stop it: whether a patch would change the request is
// the knowledge of the caller, which leaves the patch out to say so.
func TestConvertChatCompletionsRequestPatchStopsPassThrough(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, original := newPassthroughRequest(
		t,
		`{ "model": "gpt-4o", "messages": [], "stream": false }`,
	)
	result, err := ConvertChatCompletionsRequest(
		m,
		req,
		false,
		func(node *ast.Node) error { return nil },
	)
	require.NoError(t, err)
	assert.NotEqual(t, original, readConvertResultBody(t, result.Body))
}

// A nil patch is no patch at all: the request still passes through.
func TestConvertChatCompletionsRequestNilPatchPassesThrough(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	req, original := newPassthroughRequest(
		t,
		`{ "model": "gpt-4o", "messages": [], "stream": false }`,
	)
	result, err := ConvertChatCompletionsRequest(m, req, false, nil)
	require.NoError(t, err)
	assert.Equal(t, original, readConvertResultBody(t, result.Body))
}

// A response creation request whose input carries no items and whose model
// needs no mapping passes through, and still marks the meta when its body
// mentions the image generation tool.
func TestConvertResponseRequestPassesUnchangedRequestThrough(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5"}

	with := `{ "model": "gpt-5", "input": "draw a cat", "tools": [{"type": "image_generation"}] }`
	req, original := newPassthroughRequest(t, with)
	result, err := ConvertResponseRequest(m, req)
	require.NoError(t, err)
	assert.Equal(t, original, readConvertResultBody(t, result.Body))
	assert.True(t, m.GetBool(metaOpenAIResponsesImageGeneration))

	// An input of items is normalized, so it is parsed.
	items := `{"model":"gpt-5","input":[{"role":"system","content":"be nice"},{"role":"user","content":"hi"}]}`
	req, _ = newPassthroughRequest(t, items)
	result, err = ConvertResponseRequest(m, req)
	require.NoError(t, err)

	parsed := readConvertResultBody(t, result.Body)
	assert.Contains(t, string(parsed), `"role":"developer"`)

	// A model that needs mapping is parsed.
	mapped := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5.1"}
	req, _ = newPassthroughRequest(t, `{ "model": "gpt-5", "input": "hi" }`)
	result, err = ConvertResponseRequest(mapped, req)
	require.NoError(t, err)

	parsed = readConvertResultBody(t, result.Body)
	assert.Contains(t, string(parsed), `"model":"gpt-5.1"`)
}

// The probe of the effort of a response creation request names the requests
// the effort patch would rewrite.
func TestRequestCarriesResponsesReasoningEffort(t *testing.T) {
	t.Parallel()

	without := `{ "model": "gpt-5", "input": "hi" }`
	req, _ := newPassthroughRequest(t, without)
	assert.False(t, RequestCarriesResponsesReasoningEffort(req))

	with := `{ "model": "gpt-5", "input": "hi", "reasoning": {"effort": "medium"} }`
	req, _ = newPassthroughRequest(t, with)
	assert.True(t, RequestCarriesResponsesReasoningEffort(req))
}
