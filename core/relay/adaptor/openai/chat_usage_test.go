package openai_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The request estimates 7 prompt tokens, so a number filled in by the handler
// can be told apart from one the upstream reported. Every case reports a
// total of 15 tokens, in one way or another.
func assertUsage(t *testing.T, usage model.Usage, promptTokens int64) {
	t.Helper()

	assert.EqualValues(t, promptTokens, usage.InputTokens)
	assert.EqualValues(t, 15-promptTokens, usage.OutputTokens)
	assert.EqualValues(t, 15, usage.TotalTokens)
}

func TestHandlerCompletesReportedUsage(t *testing.T) {
	t.Parallel()

	const response = `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}], "usage": %s}`

	for name, tt := range map[string]struct {
		usage        string
		promptTokens int64
	}{
		"prompt and completion, no total": {
			usage:        `{"prompt_tokens": 10, "completion_tokens": 5}`,
			promptTokens: 10,
		},
		"prompt and total": {
			usage:        `{"prompt_tokens": 10, "total_tokens": 15}`,
			promptTokens: 10,
		},
		"completion and total": {
			usage:        `{"completion_tokens": 5, "total_tokens": 15}`,
			promptTokens: 10,
		},
		"only total": {
			usage:        `{"total_tokens": 15}`,
			promptTokens: 7,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			w, result := forwardChatResponse(t, mt, nil, fmt.Sprintf(response, tt.usage))

			assertUsage(t, result.Usage, tt.promptTokens)

			usage := responseUsage(t, decodeResponse(t, w.Body.String()))
			assert.EqualValues(t, tt.promptTokens, usage["prompt_tokens"])
			assert.EqualValues(t, 15-tt.promptTokens, usage["completion_tokens"])
			assert.EqualValues(t, 15, usage["total_tokens"])
		})
	}
}

// Choices that do not decode to the response schema carry nothing to count.
// The response is still delivered, with the part of the usage that is known.
func TestHandlerKeepsResponseWhoseChoicesDoNotDecode(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "m",
		ActualModel:  "m",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	w, result := forwardChatResponse(
		t,
		mt,
		nil,
		`{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [{"index": "0", "message": {"content": "hi"}}], "usage": {"prompt_tokens": 10}}`,
	)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.EqualValues(t, 10, result.Usage.InputTokens)
	assert.EqualValues(t, 0, result.Usage.OutputTokens)
	assert.EqualValues(t, 10, result.Usage.TotalTokens)
	assert.Contains(t, w.Body.String(), `"content": "hi"`)
}

func TestStreamHandlerCompletesReportedUsage(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		usage        string
		promptTokens int64
	}{
		"prompt and completion, no total": {
			usage:        `{"prompt_tokens": 10, "completion_tokens": 5}`,
			promptTokens: 10,
		},
		"prompt and total": {
			usage:        `{"prompt_tokens": 10, "total_tokens": 15}`,
			promptTokens: 10,
		},
		"completion and total": {
			usage:        `{"completion_tokens": 5, "total_tokens": 15}`,
			promptTokens: 10,
		},
		"only total": {
			usage:        `{"total_tokens": 15}`,
			promptTokens: 7,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}
			chunk := `data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "m", "choices": [], "usage": ` +
				tt.usage + `}`

			w, result := forwardChatStream(t, mt, nil, chunk)

			assertUsage(t, result.Usage, tt.promptTokens)
			require.Len(t, chatStreamChunks(t, w.Body.String()), 1)
		})
	}
}
