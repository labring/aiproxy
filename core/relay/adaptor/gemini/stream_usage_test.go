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

// sseStream writes events the way an upstream sends them.
func sseStream(events ...string) string {
	var stream strings.Builder

	for _, event := range events {
		stream.WriteString("data: ")
		stream.WriteString(event)
		stream.WriteString("\n\n")
	}

	return stream.String()
}

// forwardStream runs a stream handler against an upstream stream.
func forwardStream(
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

// lastStreamUsage decodes the usage of the last event of a stream that
// reports one.
func lastStreamUsage(t *testing.T, stream string, v any) {
	t.Helper()

	var last json.RawMessage

	for line := range strings.SplitSeq(stream, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}

		var fields map[string]json.RawMessage
		if sonic.UnmarshalString(data, &fields) != nil {
			continue
		}

		if usage := fields["usage"]; len(usage) > 0 && string(usage) != "null" {
			last = usage
		}

		if usage := fields["usageMetadata"]; len(usage) > 0 && string(usage) != "null" {
			last = usage
		}
	}

	require.NotNil(t, last, "no event of the stream reports a usage")
	require.NoError(t, sonic.Unmarshal(last, v))
}

// The request estimates 7 prompt tokens and the response text counts 1 token,
// so a number filled in by the handler can be told apart from one the upstream
// reported.
func TestStreamHandlersCompleteMissingUsage(t *testing.T) {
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
		"only prompt reported": {
			usage:        `, "usageMetadata": {"promptTokenCount": 10}`,
			promptTokens: 10,
			outputTokens: 1,
		},
		"complete": {
			usage:        `, "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 2, "totalTokenCount": 12}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		for format, handler := range map[string]responseHandler{
			"gemini": gemini.NativeStreamHandler,
			"openai": gemini.StreamHandler,
			"claude": gemini.ClaudeStreamHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "gemini-2.5-flash",
					ActualModel:  "gemini-2.5-flash",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				stream := sseStream(
					`{"candidates": [{"content": {"role": "model", "parts": [{"text": "hi"}]}, "index": 0}]}`,
					`{"candidates": [{"content": {"role": "model", "parts": []}, "finishReason": "STOP", "index": 0}]`+
						tt.usage+`}`,
				)

				w, result, err := forwardStream(t, handler, mt, stream)
				require.Nil(t, err)

				assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
				assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
				assert.EqualValues(
					t,
					tt.promptTokens+tt.outputTokens,
					result.Usage.TotalTokens,
				)

				// The native stream is forwarded as received. The others are
				// built by the proxy and report the usage that is billed.
				switch format {
				case "gemini":
					assert.Equal(t, stream, w.Body.String())
				case "openai":
					var usage struct {
						PromptTokens     int64 `json:"prompt_tokens"`
						CompletionTokens int64 `json:"completion_tokens"`
					}

					lastStreamUsage(t, w.Body.String(), &usage)
					assert.EqualValues(t, tt.promptTokens, usage.PromptTokens)
					assert.EqualValues(t, tt.outputTokens, usage.CompletionTokens)
				case "claude":
					var usage struct {
						InputTokens  int64 `json:"input_tokens"`
						OutputTokens int64 `json:"output_tokens"`
					}

					lastStreamUsage(t, w.Body.String(), &usage)
					assert.EqualValues(t, tt.promptTokens, usage.InputTokens)
					assert.EqualValues(t, tt.outputTokens, usage.OutputTokens)
				}
			})
		}
	}
}

// A stream without output, such as a prompt an upstream blocks, is not
// billed when it reports no usage.
func TestStreamHandlersLeaveStreamWithoutOutputUnbilled(t *testing.T) {
	t.Parallel()

	stream := sseStream(`{"candidates": [], "promptFeedback": {"blockReason": "SAFETY"}}`)

	for format, handler := range map[string]responseHandler{
		"gemini": gemini.NativeStreamHandler,
		"openai": gemini.StreamHandler,
		"claude": gemini.ClaudeStreamHandler,
	} {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "gemini-2.5-flash",
				ActualModel:  "gemini-2.5-flash",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			_, result, err := forwardStream(t, handler, mt, stream)
			require.Nil(t, err)

			assert.Equal(t, model.Usage{}, result.Usage)
		})
	}
}
