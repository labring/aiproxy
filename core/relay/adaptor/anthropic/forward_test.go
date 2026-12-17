package anthropic_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The upstream payloads carry spaces between their members so that a
// forwarded payload can be told apart from a re-serialized one, which compacts
// them.
const (
	claudeMessageStart = `data: {"type": "message_start", "message": {"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": [], "usage": {"input_tokens": 10, "output_tokens": 1}}}`
	claudeContentDelta = `data: {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "hi"}}`
	claudeResponseBody = `{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5", "content": [{"type": "text", "text": "hi"}], "stop_reason": "end_turn", "usage": {"input_tokens": 10, "output_tokens": 2}}`
)

func forwardClaudeStream(
	t *testing.T,
	mt *meta.Meta,
	events ...string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	body := strings.Join(append(events, "", "data: [DONE]", ""), "\n\n")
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
		"/v1/messages",
		nil,
	)

	result, err := anthropic.StreamHandler(mt, c, resp)
	require.Nil(t, err)

	return w, result
}

func forwardClaudeResponse(t *testing.T, mt *meta.Meta, body string) *httptest.ResponseRecorder {
	t.Helper()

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
		"/v1/messages",
		nil,
	)

	_, err := anthropic.Handler(mt, c, resp)
	require.Nil(t, err)

	return w
}

func TestClaudeStreamHandlerForwardsEventsWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	const messageStop = `data: {"type": "message_stop"}`

	w, result := forwardClaudeStream(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5", ActualModel: "claude-sonnet-4-5"},
		claudeMessageStart, claudeContentDelta, messageStop,
	)

	assert.Equal(t,
		"event: message_start\n"+claudeMessageStart+"\n\n"+
			"event: content_block_delta\n"+claudeContentDelta+"\n\n"+
			"event: message_stop\n"+messageStop+"\n\n",
		w.Body.String(),
	)
	assert.Equal(t, "msg_1", result.UpstreamID)
	assert.EqualValues(t, 10, result.Usage.InputTokens)
}

func TestClaudeStreamHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w, result := forwardClaudeStream(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5-20250929", ActualModel: "claude-sonnet-4-5"},
		claudeMessageStart, claudeContentDelta,
	)

	out := w.Body.String()
	assert.Contains(t, out, `"model":"claude-sonnet-4-5-20250929"`)
	assert.NotContains(t, out, `"claude-sonnet-4-5"`)
	assert.Contains(t, out, "event: content_block_delta\n"+claudeContentDelta+"\n\n")
	assert.Equal(t, "msg_1", result.UpstreamID)
}

func TestClaudeHandlerForwardsResponseWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	w := forwardClaudeResponse(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5", ActualModel: "claude-sonnet-4-5"},
		claudeResponseBody,
	)

	assert.Equal(t, claudeResponseBody, w.Body.String())
	assert.Equal(t, strconv.Itoa(len(claudeResponseBody)), w.Header().Get("Content-Length"))
}

func TestClaudeHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w := forwardClaudeResponse(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5-20250929", ActualModel: "claude-sonnet-4-5"},
		claudeResponseBody,
	)

	assert.Contains(t, w.Body.String(), `"model":"claude-sonnet-4-5-20250929"`)
	assert.NotContains(t, w.Body.String(), `"claude-sonnet-4-5"`)
}

// A null model reads as an empty string, so the handlers must not mistake it
// for a requested empty model.
func TestClaudeHandlersRewriteNullModel(t *testing.T) {
	t.Parallel()

	const message = `"model": null, "content": [], "usage": {"input_tokens": 10, "output_tokens": 1}`

	for name, origin := range map[string]string{"empty requested model": "", "requested model": "claude"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mt := &meta.Meta{OriginModel: origin, ActualModel: origin}

			w, _ := forwardClaudeStream(
				t,
				mt,
				`data: {"type": "message_start", "message": {"id": "msg_1", "type": "message", "role": "assistant", `+message+`}}`,
			)

			_, payload, _ := strings.Cut(w.Body.String(), "data: ")

			var event struct {
				Message map[string]any `json:"message"`
			}
			require.NoError(t, json.Unmarshal([]byte(strings.SplitN(payload, "\n", 2)[0]), &event))
			assert.Equal(t, origin, event.Message["model"])

			w = forwardClaudeResponse(
				t,
				mt,
				`{"id": "msg_1", "type": "message", "role": "assistant", `+message+`}`,
			)

			var response struct {
				Model any `json:"model"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, origin, response.Model)
		})
	}
}
