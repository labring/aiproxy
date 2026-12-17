package anthropic_test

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
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A delta carries neither a usage nor an error, so it is forwarded as
// received. The usage of a later event is still applied on top of the one the
// stream started with.
func TestClaudeStreamHandlerAppliesUsageReportedAfterDeltas(t *testing.T) {
	t.Parallel()

	const (
		messageDelta = `data: {"type": "message_delta", "delta": {"stop_reason": "end_turn"}, "usage": {"output_tokens": 5}}`
		messageStop  = `data: {"type": "message_stop"}`
	)

	w, result := forwardClaudeStream(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5", ActualModel: "claude-sonnet-4-5"},
		claudeMessageStart, claudeContentDelta, messageDelta, messageStop,
	)

	assert.Equal(t,
		"event: message_start\n"+claudeMessageStart+"\n\n"+
			"event: content_block_delta\n"+claudeContentDelta+"\n\n"+
			"event: message_delta\n"+messageDelta+"\n\n"+
			"event: message_stop\n"+messageStop+"\n\n",
		w.Body.String(),
	)
	assert.Equal(t, "msg_1", result.UpstreamID)
	assert.EqualValues(t, 10, result.Usage.InputTokens)
	assert.EqualValues(t, 5, result.Usage.OutputTokens)
}

// Until a usage arrives the content of the stream is still read, so that the
// completion tokens can be counted when the upstream reports none.
func TestClaudeStreamHandlerCountsContentWhenNoUsageIsReported(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "claude-sonnet-4-5",
		ActualModel:  "claude-sonnet-4-5",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	_, result := forwardClaudeStream(t, mt, claudeContentDelta)

	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(
		t,
		openai.CountTokenText("hi", "claude-sonnet-4-5"),
		result.Usage.OutputTokens,
	)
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
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	result, err := handler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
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
		startUsage   string
		deltaUsage   string
		promptTokens int64
		outputTokens int64
	}{
		"no usage": {
			promptTokens: 7,
			outputTokens: 1,
		},
		"empty usage": {
			startUsage:   `, "usage": {"input_tokens": 0, "output_tokens": 0}`,
			promptTokens: 7,
			outputTokens: 1,
		},
		"complete": {
			startUsage:   `, "usage": {"input_tokens": 10, "output_tokens": 1}`,
			deltaUsage:   `, "usage": {"output_tokens": 2}`,
			promptTokens: 10,
			outputTokens: 2,
		},
	} {
		for format, handler := range map[string]responseHandler{
			"claude": anthropic.StreamHandler,
			"openai": anthropic.OpenAIStreamHandler,
			"gemini": anthropic.GeminiStreamHandler,
		} {
			t.Run(name+" in "+format+" format", func(t *testing.T) {
				t.Parallel()

				mt := &meta.Meta{
					OriginModel:  "claude-sonnet-4-5",
					ActualModel:  "claude-sonnet-4-5",
					RequestUsage: model.Usage{InputTokens: 7},
				}

				stream := strings.Join([]string{
					`data: {"type": "message_start", "message": {"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": []` +
						tt.startUsage + `}}`,
					`data: {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}}`,
					claudeContentDelta,
					`data: {"type": "content_block_stop", "index": 0}`,
					`data: {"type": "message_delta", "delta": {"stop_reason": "end_turn"}` + tt.deltaUsage + `}`,
					`data: {"type": "message_stop"}`,
					``,
				}, "\n\n")

				w, result, err := forwardStream(t, handler, mt, stream)
				require.Nil(t, err)

				assert.EqualValues(t, tt.promptTokens, result.Usage.InputTokens)
				assert.EqualValues(t, tt.outputTokens, result.Usage.OutputTokens)
				assert.EqualValues(
					t,
					tt.promptTokens+tt.outputTokens,
					result.Usage.TotalTokens,
				)

				// The native stream is forwarded as received, a stream without
				// a usage included. The other two are built by the proxy, and
				// the OpenAI one ends with the usage that is billed.
				if format == "claude" {
					assert.Contains(t, w.Body.String(), claudeContentDelta+"\n\n")
				}

				if format == "openai" {
					var usage struct {
						PromptTokens     int64 `json:"prompt_tokens"`
						CompletionTokens int64 `json:"completion_tokens"`
					}

					lastStreamUsage(t, w.Body.String(), &usage)
					assert.EqualValues(t, tt.promptTokens, usage.PromptTokens)
					assert.EqualValues(t, tt.outputTokens, usage.CompletionTokens)
				}
			})
		}
	}
}

// The thinking of a stream is output too.
func TestStreamHandlersCountThinking(t *testing.T) {
	t.Parallel()

	for format, handler := range map[string]responseHandler{
		"claude": anthropic.StreamHandler,
		"openai": anthropic.OpenAIStreamHandler,
		"gemini": anthropic.GeminiStreamHandler,
	} {
		t.Run(format+" format", func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{
				OriginModel:  "claude-sonnet-4-5",
				ActualModel:  "claude-sonnet-4-5",
				RequestUsage: model.Usage{InputTokens: 7},
			}

			stream := strings.Join([]string{
				`data: {"type": "message_start", "message": {"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": []}}`,
				`data: {"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "think"}}`,
				`data: {"type": "content_block_delta", "index": 1, "delta": {"type": "text_delta", "text": "hi"}}`,
				`data: {"type": "message_stop"}`,
				``,
			}, "\n\n")

			_, result, err := forwardStream(t, handler, mt, stream)
			require.Nil(t, err)

			assert.EqualValues(t, 7, result.Usage.InputTokens)
			assert.Greater(
				t,
				int64(result.Usage.OutputTokens),
				int64(1),
				"the thinking is counted",
			)
			assert.EqualValues(
				t,
				int64(result.Usage.InputTokens)+int64(result.Usage.OutputTokens),
				int64(result.Usage.TotalTokens),
			)
		})
	}
}
