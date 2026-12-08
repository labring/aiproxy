//nolint:testpackage
package openai

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The request estimates 7 prompt tokens and the response text counts 1 token,
// so a number filled in by the handler can be told apart from one the upstream
// reported.
func TestHandlersCompleteMissingUsage(t *testing.T) {
	t.Parallel()

	const response = `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}]%s}`

	for name, tt := range map[string]struct {
		usage        string
		promptTokens int64
		outputTokens int64
	}{
		"no usage": {
			promptTokens: 7,
			outputTokens: 1,
		},
		"null usage": {
			usage:        `, "usage": null`,
			promptTokens: 7,
			outputTokens: 1,
		},
		"only prompt reported": {
			usage:        `, "usage": {"prompt_tokens": 10}`,
			promptTokens: 10,
			outputTokens: 1,
		},
		"complete": {
			usage:        `, "usage": {"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		for format, handler := range map[string]responseHandler{
			"claude": ClaudeHandler,
			"gemini": GeminiHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "m",
					ActualModel:  "m",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				w, result, err := forwardUpstreamResponse(
					t,
					handler,
					mt,
					fmt.Sprintf(response, tt.usage),
				)
				require.Nil(t, err)

				assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
				assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
				assert.EqualValues(t, tt.promptTokens+tt.outputTokens, result.Usage.TotalTokens)

				// The response reports the usage that is billed.
				var body struct {
					Usage *struct {
						InputTokens  int64 `json:"input_tokens"`
						OutputTokens int64 `json:"output_tokens"`
					} `json:"usage"`
					UsageMetadata *struct {
						PromptTokenCount     int64 `json:"promptTokenCount"`
						CandidatesTokenCount int64 `json:"candidatesTokenCount"`
						TotalTokenCount      int64 `json:"totalTokenCount"`
					} `json:"usageMetadata"`
				}

				require.NoError(t, sonic.UnmarshalString(w.Body.String(), &body))

				if format == "claude" {
					require.NotNil(t, body.Usage)
					assert.EqualValues(t, tt.promptTokens, body.Usage.InputTokens)
					assert.EqualValues(t, tt.outputTokens, body.Usage.OutputTokens)
				} else {
					require.NotNil(t, body.UsageMetadata)
					assert.EqualValues(t, tt.promptTokens, body.UsageMetadata.PromptTokenCount)
					assert.EqualValues(t, tt.outputTokens, body.UsageMetadata.CandidatesTokenCount)
					assert.EqualValues(
						t,
						tt.promptTokens+tt.outputTokens,
						body.UsageMetadata.TotalTokenCount,
					)
				}
			})
		}
	}
}

// A response without output, such as an error an upstream sends with HTTP
// 200, is not billed.
func TestHandlersLeaveResponseWithoutOutputUnbilled(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"error body":   `{"error": {"message": "bad", "type": "invalid_request_error"}}`,
		"no choices":   `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": []}`,
		"empty object": `{}`,
		"null usage":   `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [], "usage": null}`,
		"zero usage": `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [], ` +
			`"usage": {"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}}`,
	} {
		for format, handler := range map[string]responseHandler{
			"claude": ClaudeHandler,
			"gemini": GeminiHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "m",
					ActualModel:  "m",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				_, result, err := forwardUpstreamResponse(t, handler, mt, body)
				if name == "error body" {
					require.NotNil(t, err)
					assert.Equal(t, http.StatusBadGateway, err.StatusCode())
				} else {
					require.Nil(t, err)
				}

				assert.Equal(t, model.Usage{}, result.Usage)
			})
		}
	}
}

// The details of a reported usage are kept.
func TestHandlersKeepReportedUsage(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "m",
		ActualModel:  "m",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	const body = `{"id": "chatcmpl-1", "object": "chat.completion", "model": "m", "choices": [{"index": 0, "message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12, "prompt_tokens_details": {"cached_tokens": 4}}}`

	for format, handler := range map[string]responseHandler{
		"claude": ClaudeHandler,
		"gemini": GeminiHandler,
	} {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			_, result, err := forwardUpstreamResponse(t, handler, mt, body)
			require.Nil(t, err)

			assert.EqualValues(t, 10, result.Usage.InputTokens)
			assert.EqualValues(t, 2, result.Usage.OutputTokens)
			assert.EqualValues(t, 12, result.Usage.TotalTokens)
			assert.EqualValues(t, 4, result.Usage.CachedTokens)
		})
	}
}
