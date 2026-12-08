package openai_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// responseEvent returns one event of a Responses stream.
func responseEvent(kind, fields string) string {
	return "event: " + kind + "\ndata: {\"type\":\"" + kind + "\"" + fields + "}\n\n"
}

// claudeStreamTrace checks the order of the content blocks of a Claude stream
// and returns it in a short form.
func claudeStreamTrace(t *testing.T, body string) string {
	t.Helper()

	var (
		trace []string
		open  = -1
		next  = 0
	)

	for line := range strings.SplitSeq(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}

		var event struct {
			Type  string `json:"type"`
			Index *int   `json:"index"`
			Delta *struct {
				Type string `json:"type"`
			} `json:"delta"`
			ContentBlock *struct {
				Type string `json:"type"`
			} `json:"content_block"`
		}

		require.NoError(t, json.Unmarshal([]byte(data), &event))

		index := -1
		if event.Index != nil {
			index = *event.Index
		}

		switch event.Type {
		case "content_block_start":
			require.Equal(t, -1, open, "a block starts while another is open")
			require.Equal(t, next, index, "blocks are numbered in order")

			open, next = index, next+1
			trace = append(trace, fmt.Sprintf("start(%d,%s)", index, event.ContentBlock.Type))
		case "content_block_delta":
			require.Equal(t, open, index, "a delta is written into the open block")
			trace = append(trace, fmt.Sprintf("delta(%d,%s)", index, event.Delta.Type))
		case "content_block_stop":
			require.Equal(t, open, index, "the open block is stopped")
			trace = append(trace, fmt.Sprintf("stop(%d)", index))

			open = -1
		case "message_start", "message_delta", "message_stop":
			require.Equal(t, -1, open, "the message goes on with an open block")

			trace = append(trace, event.Type)
		}
	}

	require.Equal(t, -1, open, "the stream ends with an open block")

	return strings.Join(trace, " ")
}

func TestConvertResponsesToClaudeStreamResponseKeepsBlocksValid(t *testing.T) {
	var (
		created = responseEvent(
			"response.created",
			`,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-5","output":[]}`,
		)
		item = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[` +
			`{"type":"output_text","text":"Hello","annotations":[]}]}`
		completed = responseEvent(
			"response.completed",
			`,"response":{"id":"resp_1","object":"response","status":"completed","model":"gpt-5","output":[`+item+`]}`,
		)

		messageAdded = responseEvent(
			"response.output_item.added",
			`,"output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}`,
		)
		partAdded = responseEvent(
			"response.content_part.added",
			`,"item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":"","annotations":[]}`,
		)
		hello = responseEvent("response.output_text.delta",
			`,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello"`)
		world = responseEvent("response.output_text.delta",
			`,"item_id":"msg_1","output_index":0,"content_index":0,"delta":" World"`)
		messageDone = responseEvent("response.output_item.done", `,"output_index":0,"item":`+item)

		reasoningAdded = responseEvent(
			"response.output_item.added",
			`,"output_index":0,"item":{"id":"rs_1","type":"reasoning","status":"in_progress","summary":[]}`,
		)
		thinking = responseEvent(
			"response.reasoning_text.delta",
			`,"item_id":"rs_1","output_index":0,"delta":"Let me think"`,
		)
		reasoningDone = responseEvent(
			"response.output_item.done",
			`,"output_index":0,"item":{"id":"rs_1","type":"reasoning","status":"completed","summary":[]}`,
		)

		// the way the API reports the reasoning of most of its models
		summaryAdded = responseEvent(
			"response.output_item.added",
			`,"output_index":0,"item":{"id":"rs_2","type":"reasoning","status":"in_progress","summary":[]}`,
		)
		summaryPart = responseEvent(
			"response.reasoning_summary_part.added",
			`,"item_id":"rs_2","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":""}`,
		)
		summary = responseEvent(
			"response.reasoning_summary_text.delta",
			`,"item_id":"rs_2","output_index":0,"summary_index":0,"delta":"The user greets"`,
		)
		summaryDone = responseEvent(
			"response.output_item.done",
			`,"output_index":0,"item":{"id":"rs_2","type":"reasoning","status":"completed","summary":[{"type":"summary_text","text":"The user greets"}]}`,
		)

		searchAdded = responseEvent(
			"response.output_item.added",
			`,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress"}`,
		)
		searchDone = responseEvent("response.output_item.done",
			`,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed"}`)

		toolAdded = responseEvent(
			"response.output_item.added",
			`,"output_index":0,"item":{"id":"fc_1","type":"function_call","status":"in_progress","call_id":"call_1","name":"get_weather","arguments":""}`,
		)
		arguments = responseEvent("response.function_call_arguments.delta",
			`,"item_id":"fc_1","output_index":0,"delta":"{\"city\":\"Paris\"}"`)
		toolDone = responseEvent(
			"response.output_item.done",
			`,"output_index":0,"item":{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}`,
		)
	)

	tests := []struct {
		name   string
		stream string
		want   string
		// thinking is the text the thinking blocks carry.
		thinking string
	}{
		{
			name:   "message",
			stream: created + messageAdded + partAdded + hello + world + messageDone + completed,
			want:   "message_start start(0,text) delta(0,text_delta) delta(0,text_delta) stop(0) message_delta message_stop",
		},
		{
			// the completion of a built-in tool has no block of its own
			name:   "built-in tool call before the message",
			stream: created + searchAdded + searchDone + messageAdded + partAdded + hello + messageDone + completed,
			want:   "message_start start(0,text) delta(0,text_delta) stop(0) message_delta message_stop",
		},
		{
			// the way a simplified implementation of the API reports the output
			name:   "delta without the events that introduce the part",
			stream: created + hello + world + messageDone + completed,
			want:   "message_start start(0,text) delta(0,text_delta) delta(0,text_delta) stop(0) message_delta message_stop",
		},
		{
			name: "reasoning then text",
			stream: created + reasoningAdded + thinking + reasoningDone + messageAdded + partAdded + hello +
				messageDone + completed,
			want: "message_start start(0,thinking) delta(0,thinking_delta) stop(0) " +
				"start(1,text) delta(1,text_delta) stop(1) message_delta message_stop",
			thinking: "Let me think",
		},
		{
			// a block stays open for as long as the output item does
			name:   "two text parts in one item",
			stream: created + messageAdded + partAdded + hello + partAdded + world + messageDone + completed,
			want:   "message_start start(0,text) delta(0,text_delta) delta(0,text_delta) stop(0) message_delta message_stop",
		},
		{
			name:   "item is not reported as done",
			stream: created + messageAdded + partAdded + hello + completed,
			want:   "message_start start(0,text) delta(0,text_delta) stop(0) message_delta message_stop",
		},
		{
			name:   "text while the reasoning item is not reported as done",
			stream: created + reasoningAdded + thinking + messageAdded + partAdded + hello + completed,
			want: "message_start start(0,thinking) delta(0,thinking_delta) stop(0) " +
				"start(1,text) delta(1,text_delta) stop(1) message_delta message_stop",
			thinking: "Let me think",
		},
		{
			name: "reasoning summary then text",
			stream: created + summaryAdded + summaryPart + summary + summaryDone + messageAdded + partAdded +
				hello + messageDone + completed,
			want: "message_start start(0,thinking) delta(0,thinking_delta) stop(0) " +
				"start(1,text) delta(1,text_delta) stop(1) message_delta message_stop",
			thinking: "The user greets",
		},
		{
			// the summary is the first output, so it starts the message
			name:   "reasoning summary delta without the events that introduce it",
			stream: created + summary + summaryDone + messageAdded + partAdded + hello + messageDone + completed,
			want: "message_start start(0,thinking) delta(0,thinking_delta) stop(0) " +
				"start(1,text) delta(1,text_delta) stop(1) message_delta message_stop",
			thinking: "The user greets",
		},
		{
			name: "function call then text",
			stream: created + toolAdded + arguments + toolDone + messageAdded + partAdded + hello +
				messageDone + completed,
			want: "message_start start(0,tool_use) delta(0,input_json_delta) stop(0) " +
				"start(1,text) delta(1,text_delta) stop(1) message_delta message_stop",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/messages",
				nil,
			)

			_, err := openai.ConvertResponsesToClaudeStreamResponse(
				&meta.Meta{ActualModel: "gpt-5", OriginModel: "gpt-5"},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewBufferString(tt.stream)),
					Header:     make(http.Header),
				},
			)
			require.NoError(t, err)

			body := recorder.Body.String()
			assert.Equal(t, tt.want, claudeStreamTrace(t, body))

			var thinking strings.Builder

			for line := range strings.SplitSeq(body, "\n") {
				data, ok := strings.CutPrefix(line, "data: ")
				if !ok {
					continue
				}

				var event relaymodel.ClaudeStreamResponse

				require.NoError(t, json.Unmarshal([]byte(data), &event))

				if event.Delta != nil &&
					event.Delta.Type == relaymodel.ClaudeDeltaTypeThinkingDelta {
					thinking.WriteString(event.Delta.Thinking)
				}
			}

			assert.Equal(t, tt.thinking, thinking.String())
		})
	}
}
