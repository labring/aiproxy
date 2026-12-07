package openai_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The chunks carry spaces between their members so that a forwarded chunk can
// be told apart from a re-serialized one, which compacts them.
const (
	streamContentChunk   = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "deepseek-chat", "choices": [{"index": 0, "delta": {"content": "hi"}, "finish_reason": null}]}`
	streamReasoningChunk = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "deepseek-chat", "choices": [{"index": 0, "delta": {"reasoning": "hmm"}, "finish_reason": null}]}`
	streamUsageChunk     = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "deepseek-chat", "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4}}`
)

func forwardChatStream(
	t *testing.T,
	mt *meta.Meta,
	preHandler openai.PreHandler,
	chunks ...string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	body := strings.Join(append(chunks, "", "data: [DONE]", ""), "\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	result, err := openai.StreamHandler(mt, c, resp, preHandler)
	require.Nil(t, err)

	return w, result
}

// chatStreamChunks returns the JSON chunks of a forwarded chat stream.
func chatStreamChunks(t *testing.T, body string) []map[string]any {
	t.Helper()

	var chunks []map[string]any
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.HasPrefix(line, "data: ") || line == "data: [DONE]" {
			continue
		}

		var chunk map[string]any
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk))
		chunks = append(chunks, chunk)
	}

	return chunks
}

// chatStreamDelta returns choices[0].delta of a chat stream chunk.
func chatStreamDelta(t *testing.T, chunk map[string]any) map[string]any {
	t.Helper()

	choices, ok := chunk["choices"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, choices)

	delta, ok := choices[0].(map[string]any)["delta"].(map[string]any)
	require.True(t, ok)

	return delta
}

// chatStreamUsage returns the usage of a chat stream chunk.
func chatStreamUsage(t *testing.T, chunk map[string]any) map[string]any {
	t.Helper()

	usage, ok := chunk["usage"].(map[string]any)
	require.True(t, ok)

	return usage
}

func TestStreamHandlerForwardsChunksWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	w, result := forwardChatStream(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		nil,
		streamContentChunk, streamUsageChunk,
	)

	want := streamContentChunk + "\n\n" + streamUsageChunk + "\n\ndata: [DONE]\n\n"

	assert.Equal(t, want, w.Body.String())
	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.EqualValues(t, 1, result.Usage.OutputTokens)
	assert.Equal(t, "chatcmpl-1", result.UpstreamID)
}

func TestStreamHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w, _ := forwardChatStream(t,
		&meta.Meta{OriginModel: "gpt-4o", ActualModel: "deepseek-chat"},
		nil,
		streamContentChunk, streamUsageChunk,
	)

	chunks := chatStreamChunks(t, w.Body.String())
	require.Len(t, chunks, 2)
	assert.NotContains(t, w.Body.String(), "deepseek-chat")

	for _, chunk := range chunks {
		assert.Equal(t, "gpt-4o", chunk["model"])
		assert.Equal(t, "chatcmpl-1", chunk["id"])
	}

	assert.Equal(t, "hi", chatStreamDelta(t, chunks[0])["content"])
	assert.EqualValues(t, 4, chatStreamUsage(t, chunks[1])["total_tokens"])
}

func TestStreamHandlerReserializesChunksAfterPreHandler(t *testing.T) {
	t.Parallel()

	preHandler := func(_ *meta.Meta, node *ast.Node) (bool, error) {
		_, err := node.GetByPath("choices", 0, "delta").Set("content", ast.NewString("rewritten"))

		return err == nil, err
	}

	w, _ := forwardChatStream(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		preHandler,
		streamContentChunk,
	)

	chunks := chatStreamChunks(t, w.Body.String())
	require.NotEmpty(t, chunks)

	assert.Equal(t, "rewritten", chatStreamDelta(t, chunks[0])["content"])
}

func TestStreamHandlerForwardsChunkWhenPreHandlerReportsNoChange(t *testing.T) {
	t.Parallel()

	w, _ := forwardChatStream(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		openai.StreamReasoningToReasoningContentPreHandler,
		streamContentChunk,
	)

	assert.True(t, strings.HasPrefix(w.Body.String(), streamContentChunk+"\n\n"))
}

func TestStreamHandlerReserializesChunkWhenPreHandlerRewritesReasoning(t *testing.T) {
	t.Parallel()

	w, _ := forwardChatStream(t,
		&meta.Meta{OriginModel: "deepseek-chat", ActualModel: "deepseek-chat"},
		openai.StreamReasoningToReasoningContentPreHandler,
		streamReasoningChunk,
	)

	chunks := chatStreamChunks(t, w.Body.String())
	require.NotEmpty(t, chunks)

	delta := chatStreamDelta(t, chunks[0])
	assert.Equal(t, "hmm", delta["reasoning_content"])
	assert.NotContains(t, delta, "reasoning")
	assert.Equal(t, "deepseek-chat", chunks[0]["model"])
}

func TestStreamHandlerEstimatesUsageWhenForwardingChunks(t *testing.T) {
	t.Parallel()

	w, result := forwardChatStream(t,
		&meta.Meta{
			OriginModel:  "deepseek-chat",
			ActualModel:  "deepseek-chat",
			RequestUsage: model.Usage{InputTokens: 3},
		},
		nil,
		streamContentChunk,
	)

	assert.EqualValues(t, 3, result.Usage.InputTokens)
	assert.Positive(t, result.Usage.OutputTokens)

	chunks := chatStreamChunks(t, w.Body.String())
	require.Len(t, chunks, 2)
	assert.Equal(t, "deepseek-chat", chunks[1]["model"])
	assert.EqualValues(t, result.Usage.TotalTokens, chatStreamUsage(t, chunks[1])["total_tokens"])
}

// A null model reads as an empty string, so the handlers must not mistake it
// for a requested empty model.
func TestStreamHandlerRewritesNullModel(t *testing.T) {
	t.Parallel()

	const chunk = `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": null, "choices": [{"index": 0, "delta": {"content": "hi"}, "finish_reason": null}]}`

	for name, origin := range map[string]string{"empty requested model": "", "requested model": "m"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w, _ := forwardChatStream(
				t,
				&meta.Meta{OriginModel: origin, ActualModel: origin},
				nil,
				chunk,
			)

			chunks := chatStreamChunks(t, w.Body.String())
			require.NotEmpty(t, chunks)
			assert.Equal(t, origin, chunks[0]["model"])
		})
	}
}
