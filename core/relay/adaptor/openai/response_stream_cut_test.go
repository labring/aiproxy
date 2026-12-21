package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	responsesCutStreamCreated = `data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-4o"}}`
	responsesCutStreamDelta   = `data: {"type":"response.output_text.delta","sequence_number":1,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hel"}`
	responsesCutStreamDone    = `data: {"type":"response.completed","sequence_number":2,"response":{"id":"resp_1","object":"response","status":"completed","model":"gpt-4o","usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}}`
	responsesCutStreamFailed  = `data: {"type":"response.failed","sequence_number":2,"response":{"id":"resp_1","object":"response","status":"failed","model":"gpt-4o","error":{"code":"server_error","message":"upstream boom"}}}`
)

func newResponsesStreamTestContext(
	t *testing.T,
	path, body string,
) (*httptest.ResponseRecorder, *gin.Context, *http.Response) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	return w, c, resp
}

// responsesStreamFrames is what a client of the Responses API receives when
// the events of the upstream are forwarded as they are: each one with its type
// as the event line.
func responsesStreamFrames(events ...string) string {
	var out strings.Builder

	for _, event := range events {
		// The type of the event is the first value of its data.
		_, rest, _ := strings.Cut(event, `:"`)
		typ, _, _ := strings.Cut(rest, `"`)

		out.WriteString("event: " + typ + "\n" + event + "\n\n")
	}

	return out.String()
}

// A native stream is the one of the upstream: it ends the way the upstream
// ended it, cut, completed or failed, and no error is added.
func TestResponseStreamHandlerCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name   string
		events []string
	}{
		{
			name: "cut mid answer",
			events: []string{
				responsesCutStreamCreated, responsesCutStreamDelta,
			},
		},
		{
			name: "completed normally",
			events: []string{
				responsesCutStreamCreated, responsesCutStreamDelta, responsesCutStreamDone,
			},
		},
		{
			name: "failed after output",
			events: []string{
				responsesCutStreamCreated, responsesCutStreamDelta, responsesCutStreamFailed,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, c, resp := newResponsesStreamTestContext(
				t,
				"/v1/responses",
				strings.Join(tt.events, "\n\n")+"\n\n",
			)
			defer resp.Body.Close()

			_, err := openai.ResponseStreamHandler(
				&meta.Meta{
					Mode:        mode.Responses,
					OriginModel: "gpt-4o",
					ActualModel: "gpt-4o",
				},
				nil,
				c,
				resp,
			)
			require.Nil(t, err)

			assert.Equal(t, responsesStreamFrames(tt.events...), w.Body.String())
		})
	}
}

func TestConvertResponsesToChatCompletionStreamResponseCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
		failed   bool
	}{
		{
			name:   "cut mid answer",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n",
		},
		{
			name:     "completed normally",
			stream:   responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamDone + "\n\n",
			complete: true,
		},
		{
			name:   "failed after output",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamFailed + "\n\n",
			failed: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, c, resp := newResponsesStreamTestContext(t, "/v1/chat/completions", tt.stream)
			defer resp.Body.Close()

			_, err := openai.ConvertResponsesToChatCompletionStreamResponse(
				&meta.Meta{
					Mode:        mode.ChatCompletions,
					OriginModel: "gpt-4o",
					ActualModel: "gpt-4o",
				},
				c,
				resp,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "Hel")

			switch {
			case tt.complete:
				assert.Contains(t, out, "data: [DONE]")
				assert.NotContains(t, out, "upstream_error")
			case tt.failed:
				assert.NotContains(t, out, "data: [DONE]")
				assert.Contains(t, out, "upstream boom")
				assert.NotContains(t, out, "response stream ended before completion")
			default:
				assert.NotContains(t, out, "data: [DONE]")
				assert.Contains(t, out, "upstream_error")
				assert.Contains(t, out, "response stream ended before completion")
			}
		})
	}
}

func TestConvertResponsesToClaudeStreamResponseCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
		failed   bool
	}{
		{
			name:   "cut mid answer",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n",
		},
		{
			name:     "completed normally",
			stream:   responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamDone + "\n\n",
			complete: true,
		},
		{
			name:   "failed after output",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamFailed + "\n\n",
			failed: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, c, resp := newResponsesStreamTestContext(t, "/v1/messages", tt.stream)
			defer resp.Body.Close()

			_, err := openai.ConvertResponsesToClaudeStreamResponse(
				&meta.Meta{
					Mode:        mode.Anthropic,
					OriginModel: "claude-sonnet-4-5",
					ActualModel: "gpt-4o",
				},
				c,
				resp,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "Hel")

			switch {
			case tt.complete:
				assert.Contains(t, out, "event: message_stop")
				assert.NotContains(t, out, "event: error")
			case tt.failed:
				assert.Contains(t, out, "event: error")
				assert.Contains(t, out, "upstream boom")
				assert.NotContains(t, out, "response stream ended before completion")
			default:
				assert.Contains(t, out, "event: error")
				assert.Contains(t, out, "upstream_error")
				assert.Contains(t, out, "response stream ended before completion")
			}
		})
	}
}

func TestConvertResponsesToGeminiStreamResponseCleanEOF(t *testing.T) {
	for _, tt := range []struct {
		name     string
		stream   string
		complete bool
		failed   bool
	}{
		{
			name:   "cut mid answer",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n",
		},
		{
			name:     "completed normally",
			stream:   responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamDone + "\n\n",
			complete: true,
		},
		{
			name:   "failed after output",
			stream: responsesCutStreamCreated + "\n\n" + responsesCutStreamDelta + "\n\n" + responsesCutStreamFailed + "\n\n",
			failed: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, c, resp := newResponsesStreamTestContext(
				t,
				"/v1beta/models/gemini-2.5-flash:streamGenerateContent",
				tt.stream,
			)
			defer resp.Body.Close()

			_, err := openai.ConvertResponsesToGeminiStreamResponse(
				&meta.Meta{
					Mode:        mode.Gemini,
					OriginModel: "gemini-2.5-flash",
					ActualModel: "gpt-4o",
				},
				c,
				resp,
			)
			require.Nil(t, err)

			out := w.Body.String()
			assert.Contains(t, out, "Hel")

			switch {
			case tt.complete:
				assert.NotContains(t, out, "upstream_error")
			case tt.failed:
				assert.Contains(t, out, "upstream boom")
				assert.NotContains(t, out, "response stream ended before completion")
			default:
				assert.Contains(t, out, "upstream_error")
				assert.Contains(t, out, "response stream ended before completion")
			}
		})
	}
}
