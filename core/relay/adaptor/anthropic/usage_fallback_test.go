package anthropic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type responseHandler func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)

func forwardResponse(
	t *testing.T,
	handler responseHandler,
	mt *meta.Meta,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	return w, result, err
}

// The request estimates 7 prompt tokens and the response text counts 1 token,
// so a number filled in by the handler can be told apart from one the upstream
// reported.
func TestNonStreamHandlersCompleteMissingUsage(t *testing.T) {
	t.Parallel()

	const response = `{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": [{"type": "text", "text": "hi"}], "stop_reason": "end_turn"%s}`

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
		"complete": {
			usage:        `, "usage": {"input_tokens": 10, "output_tokens": 2}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		for format, handler := range map[string]responseHandler{
			"claude": anthropic.Handler,
			"openai": anthropic.OpenAIHandler,
			"gemini": anthropic.GeminiHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "claude-sonnet-4-5",
					ActualModel:  "claude-sonnet-4-5",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				// The native response is forwarded as received. The others are
				// built by the proxy and report the usage that is billed.
				body := strings.ReplaceAll(response, "%s", tt.usage)

				w, result, err := forwardResponse(t, handler, mt, body)
				require.Nil(t, err)

				assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
				assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
				assert.EqualValues(t, tt.promptTokens+tt.outputTokens, result.Usage.TotalTokens)

				var reported struct {
					Usage *struct {
						PromptTokens     int64 `json:"prompt_tokens"`
						CompletionTokens int64 `json:"completion_tokens"`
					} `json:"usage"`
					UsageMetadata *struct {
						PromptTokenCount     int64 `json:"promptTokenCount"`
						CandidatesTokenCount int64 `json:"candidatesTokenCount"`
						TotalTokenCount      int64 `json:"totalTokenCount"`
					} `json:"usageMetadata"`
				}

				switch format {
				case "claude":
					assert.Equal(t, body, w.Body.String())
				case "openai":
					require.NoError(t, sonic.UnmarshalString(w.Body.String(), &reported))
					require.NotNil(t, reported.Usage)
					assert.EqualValues(t, tt.promptTokens, reported.Usage.PromptTokens)
					assert.EqualValues(t, tt.outputTokens, reported.Usage.CompletionTokens)
				case "gemini":
					require.NoError(t, sonic.UnmarshalString(w.Body.String(), &reported))
					require.NotNil(t, reported.UsageMetadata)
					assert.EqualValues(t, tt.promptTokens, reported.UsageMetadata.PromptTokenCount)
					assert.EqualValues(
						t,
						tt.outputTokens,
						reported.UsageMetadata.CandidatesTokenCount,
					)
					assert.EqualValues(
						t,
						tt.promptTokens+tt.outputTokens,
						reported.UsageMetadata.TotalTokenCount,
					)
				}
			})
		}
	}
}

// The thinking of a response is output too.
func TestNonStreamHandlersCountThinking(t *testing.T) {
	t.Parallel()

	for format, handler := range map[string]responseHandler{
		"claude": anthropic.Handler,
		"openai": anthropic.OpenAIHandler,
		"gemini": anthropic.GeminiHandler,
	} {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "claude-sonnet-4-5",
				ActualModel:  "claude-sonnet-4-5",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			const body = `{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": [{"type": "thinking", "thinking": "think", "signature": "s"}, {"type": "text", "text": "hi"}], "stop_reason": "end_turn"}`

			_, result, err := forwardResponse(t, handler, mt, body)
			require.Nil(t, err)

			assert.EqualValues(t, 7, result.Usage.InputTokens)
			assert.Positive(t, result.Usage.OutputTokens, "the thinking is counted")
			assert.EqualValues(t, 7+result.Usage.OutputTokens, result.Usage.TotalTokens)
		})
	}
}

// A response without output, such as an error an upstream sends with HTTP
// 200, is not billed.
func TestNonStreamHandlersLeaveResponseWithoutOutputUnbilled(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"error body": `{"type": "error", "error": {"type": "overloaded_error", "message": "Overloaded"}}`,
	} {
		for format, handler := range map[string]responseHandler{
			"claude": anthropic.Handler,
			"openai": anthropic.OpenAIHandler,
			"gemini": anthropic.GeminiHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "claude-sonnet-4-5",
					ActualModel:  "claude-sonnet-4-5",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				_, result, err := forwardResponse(t, handler, mt, body)

				// The native and the OpenAI format report the error.
				if format != "gemini" {
					require.NotNil(t, err)
				}

				assert.Equal(t, model.Usage{}, result.Usage)
			})
		}
	}
}
