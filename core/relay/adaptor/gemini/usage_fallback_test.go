package gemini_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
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
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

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

// The request estimates 7 prompt tokens and the response text counts 1 token,
// so a number filled in by the handler can be told apart from one the upstream
// reported.
func TestNonStreamHandlersCompleteMissingUsage(t *testing.T) {
	t.Parallel()

	const response = `{"candidates": [{"content": {"role": "model", "parts": [{"text": "hi"}]}, "finishReason": "STOP"}]%s}`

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
			usage:        `, "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 2, "totalTokenCount": 12}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		for format, handler := range map[string]responseHandler{
			"gemini": gemini.NativeHandler,
			"claude": gemini.ClaudeHandler,
			"openai": gemini.Handler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "gemini-2.5-flash",
					ActualModel:  "gemini-2.5-flash",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				body := strings.ReplaceAll(response, "%s", tt.usage)

				w, result := forwardResponse(t, handler, mt, body)

				assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
				assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
				assert.EqualValues(t, tt.promptTokens+tt.outputTokens, result.Usage.TotalTokens)

				// A response the upstream wrote is forwarded as received. One
				// the proxy builds reports the usage that is billed.
				var usage struct {
					PromptTokens     int64 `json:"prompt_tokens"`
					InputTokens      int64 `json:"input_tokens"`
					CompletionTokens int64 `json:"completion_tokens"`
					OutputTokens     int64 `json:"output_tokens"`
				}

				switch format {
				case "gemini":
					assert.Equal(t, body, w.Body.String())
				case "claude":
					require.NoError(t, decodeField(t, w.Body.String(), "usage", &usage))
					assert.EqualValues(t, tt.promptTokens, usage.InputTokens)
					assert.EqualValues(t, tt.outputTokens, usage.OutputTokens)
				case "openai":
					require.NoError(t, decodeField(t, w.Body.String(), "usage", &usage))
					assert.EqualValues(t, tt.promptTokens, usage.PromptTokens)
					assert.EqualValues(t, tt.outputTokens, usage.CompletionTokens)
				}
			})
		}
	}
}

// decodeField decodes a field of a JSON object.
func decodeField(t *testing.T, object, name string, v any) error {
	t.Helper()

	var fields map[string]json.RawMessage
	if err := sonic.UnmarshalString(object, &fields); err != nil {
		return err
	}

	return sonic.Unmarshal(fields[name], v)
}

// A response without output, such as the rejection of a prompt the upstream
// sends with HTTP 200, is not billed. An error the upstream sends with HTTP
// 200 is reported as one instead, see error_test.go.
func TestNonStreamHandlersLeaveResponseWithoutOutputUnbilled(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"no candidates":  `{"candidates": []}`,
		"empty object":   `{}`,
		"blocked prompt": `{"promptFeedback": {"blockReason": "SAFETY"}}`,
		"null usage":     `{"candidates": [], "usageMetadata": null}`,
		"empty usage":    `{"candidates": [], "usageMetadata": {}}`,
	} {
		for format, handler := range map[string]responseHandler{
			"gemini": gemini.NativeHandler,
			"claude": gemini.ClaudeHandler,
			"openai": gemini.Handler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "gemini-2.5-flash",
					ActualModel:  "gemini-2.5-flash",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				_, result := forwardResponse(t, handler, mt, body)

				assert.Equal(t, model.Usage{}, result.Usage)
			})
		}
	}
}
