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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type responseHandler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)

// forwardUpstreamResponse runs a non-stream handler against an upstream body.
func forwardUpstreamResponse(
	t *testing.T,
	handler responseHandler,
	mt *meta.Meta,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	return w, result, err
}

// forwardStream runs the stream handler against upstream chunks.
func forwardStream(
	t *testing.T,
	mt *meta.Meta,
	chunks ...string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	return forwardStreamWithPreHandler(t, mt, nil, chunks...)
}

// forwardStreamWithPreHandler runs the stream handler, with a pre-handler,
// against upstream chunks.
func forwardStreamWithPreHandler(
	t *testing.T,
	mt *meta.Meta,
	preHandler PreHandler,
	chunks ...string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	body := strings.Join(append(chunks, "", "data: [DONE]", ""), "\n\n")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := StreamHandler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	}, preHandler)
	require.Nil(t, err)

	return w, result
}

func chatResponseHandler(
	mt *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	return Handler(mt, c, resp, nil)
}

func embeddingsResponseHandler(
	mt *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	return EmbeddingsHandler(mt, c, resp, nil)
}

// A body whose syntax error lies behind the fields a handler reads first used
// to crash the handlers that rewrite it, because the body is read lazily and
// the error only surfaced when the response was edited.
func TestHandlersRejectMalformedResponse(t *testing.T) {
	t.Parallel()

	const (
		chatBody        = `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},` + "\x01" + `: 1}`
		embeddingsBody  = `{"object": "list", "data": [{"object": "embedding", "index": 0, "embedding": [0.1]}], "model": "m", "usage": {"prompt_tokens": 5, "total_tokens": 5},` + "\x01" + `: 1}`
		moderationsBody = `{"id": "modr-1", ` + "\x01" + `: 1, "model": "m", "results": [{"flagged": false}]}`
	)

	for name, tt := range map[string]struct {
		handler responseHandler
		origin  string
		body    string
	}{
		"chat, model matches":       {handler: chatResponseHandler, origin: "m", body: chatBody},
		"chat, model differs":       {handler: chatResponseHandler, origin: "gpt-4o", body: chatBody},
		"embeddings, model matches": {handler: embeddingsResponseHandler, origin: "m", body: embeddingsBody},
		"embeddings, model differs": {handler: embeddingsResponseHandler, origin: "text-embedding-3-small", body: embeddingsBody},
		"moderations, model matches": {
			handler: ModerationsHandler,
			origin:  "m",
			body:    moderationsBody,
		},
		"moderations, model differs": {
			handler: ModerationsHandler,
			origin:  "text-moderation-latest",
			body:    moderationsBody,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w, _, err := forwardUpstreamResponse(t, tt.handler,
				&meta.Meta{OriginModel: tt.origin, ActualModel: "m"}, tt.body)

			require.NotNil(t, err)
			assert.Equal(t, http.StatusInternalServerError, err.StatusCode())
			assert.Empty(t, w.Body.String())
		})
	}
}

func TestAlphaSearchHandlerRejectsMalformedResponseWhenRewriting(t *testing.T) {
	t.Parallel()

	const body = `{"model": "mapped-model", "output": "Search result", ` + "\x01" + `: 1}`

	_, _, err := forwardUpstreamResponse(t, AlphaSearchHandler,
		&meta.Meta{OriginModel: "gpt-5.6", ActualModel: "mapped-model"}, body)

	require.NotNil(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

	// Nothing is rewritten when the models match, so the body is forwarded as received.
	w, _, err := forwardUpstreamResponse(t, AlphaSearchHandler,
		&meta.Meta{OriginModel: "mapped-model", ActualModel: "mapped-model"}, body)

	require.Nil(t, err)
	assert.Equal(t, body, w.Body.String())
}

func TestStreamHandlerSkipsMalformedChunk(t *testing.T) {
	t.Parallel()

	const (
		malformed = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "upstream-model", "choices": [{"index": 0, "delta": {"content": "hidden"}, "finish_reason": null}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},` + "\x01" + `: 1}`
		content   = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "upstream-model", "choices": [{"index": 0, "delta": {"content": "hi"}, "finish_reason": "stop"}]}`
	)

	mt := &meta.Meta{
		OriginModel:  "gpt-4o",
		ActualModel:  "upstream-model",
		RequestUsage: model.Usage{InputTokens: 7},
	}
	w, result := forwardStream(t, mt, malformed, content)

	assert.NotContains(t, w.Body.String(), "hidden")
	assert.Contains(t, w.Body.String(), `"model":"gpt-4o"`)

	// The usage of the skipped chunk is not taken over, the output is counted instead.
	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(t, CountTokenText("hi", "upstream-model"), result.Usage.OutputTokens)
}

// A pre-handler edits a chunk, so a syntax error behind the fields it reads
// first has to be found before the pre-handler runs.
func TestStreamHandlerSkipsMalformedChunkBeforePreHandler(t *testing.T) {
	t.Parallel()

	const (
		malformed = `data: {"id": "chatcmpl-1", "model": "upstream-model", "choices": [{"index": 0, "delta": {"reasoning": "hidden",, "content": "c"}}]}`
		content   = `data: {"id": "chatcmpl-1", "model": "upstream-model", "choices": [{"index": 0, "delta": {"reasoning": "r", "content": "hi"}, "finish_reason": "stop"}]}`
	)

	mt := &meta.Meta{
		OriginModel:  "upstream-model",
		ActualModel:  "upstream-model",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	w, result := forwardStreamWithPreHandler(
		t,
		mt,
		StreamReasoningToReasoningContentPreHandler,
		malformed,
		content,
	)

	assert.NotContains(t, w.Body.String(), "hidden")
	assert.Contains(t, w.Body.String(), `"reasoning_content"`)
	assert.Contains(t, w.Body.String(), "hi")
	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(t, CountTokenText("hi", "upstream-model"), result.Usage.OutputTokens)
}

// A null choice carries nothing to count or forward, so it is skipped instead
// of being dereferenced.
func TestHandlersSkipNullChoice(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "m",
		ActualModel:  "m",
		RequestUsage: model.Usage{InputTokens: 7},
	}
	completionTokens := CountTokenText("hi", "m")

	_, result, err := forwardUpstreamResponse(
		t,
		chatResponseHandler,
		mt,
		`{"id": "chatcmpl-1", "model": "m", "choices": [null, {"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}]}`,
	)
	require.Nil(t, err)
	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(t, completionTokens, result.Usage.OutputTokens)
	assert.EqualValues(t, 7+completionTokens, result.Usage.TotalTokens)

	w, result := forwardStream(
		t,
		mt,
		`data: {"id": "chatcmpl-1", "model": "m", "choices": [null, {"index": 0, "delta": {"content": "hi"}, "finish_reason": "stop"}]}`,
	)

	// The chunk is forwarded as received, null choice included.
	assert.Contains(t, w.Body.String(), `"content": "hi"`)
	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(t, completionTokens, result.Usage.OutputTokens)
	assert.EqualValues(t, 7+completionTokens, result.Usage.TotalTokens)
}
