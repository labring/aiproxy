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

// forwardStreamTo runs a stream handler against an upstream stream.
func forwardStreamTo(
	t *testing.T,
	handler responseHandler,
	mt *meta.Meta,
	stream string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(stream)),
	})

	return w, result, err
}

// The request estimates 7 prompt tokens and the response text counts 1 token,
// so a number filled in by the handler can be told apart from one the upstream
// reported.
func TestGeminiStreamHandlerCompletesMissingUsage(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		usage        string
		promptTokens int64
		outputTokens int64
	}{
		"no usage": {
			promptTokens: 7,
			outputTokens: 1,
		},
		"complete": {
			usage:        `, "usage": {"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			stream := strings.Join([]string{
				`data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "m", "choices": [{"index": 0, "delta": {"role": "assistant", "content": "hi"}, "finish_reason": null}]}`,
				`data: {"id": "chatcmpl-1", "object": "chat.completion.chunk", "model": "m", "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]` +
					tt.usage + `}`,
				`data: [DONE]`,
				``,
			}, "\n\n")

			_, result, err := forwardStreamTo(t, GeminiStreamHandler, mt, stream)
			require.Nil(t, err)

			assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
			assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
			assert.EqualValues(t, tt.promptTokens+tt.outputTokens, result.Usage.TotalTokens)
		})
	}
}

func TestCompleteStreamUsage(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		usage      model.Usage
		outputText string
		want       model.Usage
	}{
		"no usage and no output": {
			want: model.Usage{},
		},
		"no usage": {
			usage:      model.Usage{WebSearchCount: 2},
			outputText: "hi",
			want:       model.Usage{InputTokens: 7, OutputTokens: 1, TotalTokens: 8, WebSearchCount: 2},
		},
		"only prompt reported": {
			usage:      model.Usage{InputTokens: 10, CachedTokens: 4},
			outputText: "hi",
			want:       model.Usage{InputTokens: 10, OutputTokens: 1, TotalTokens: 11, CachedTokens: 4},
		},
		"only output reported": {
			usage: model.Usage{OutputTokens: 2},
			want:  model.Usage{InputTokens: 7, OutputTokens: 2, TotalTokens: 9},
		},
		"complete": {
			usage:      model.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
			outputText: "hi",
			want:       model.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(
				t,
				tt.want,
				CompleteStreamUsage(tt.usage, 7, tt.outputText, "m"),
			)
		})
	}
}
