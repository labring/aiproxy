package openai_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func chatDelta(delta string) string {
	return `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":` +
		delta + "}]}\n\n"
}

func toolDelta(index, id, args string) string {
	call := `{"index":` + index + `,"function":{"arguments":` + args + `}}`
	if id != "" {
		call = `{"index":` + index + `,"id":"` + id + `","type":"function",` +
			`"function":{"name":"get_` + id + `","arguments":` + args + `}}`
	}

	return chatDelta(`{"tool_calls":[` + call + `]}`)
}

const chatToolsFinished = `data: {"id":"c1","object":"chat.completion.chunk",` +
	`"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"

func claudeStreamOf(t *testing.T, upstream string) string {
	t.Helper()

	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	_, err := openai.ClaudeStreamHandler(
		&meta.Meta{ActualModel: "gpt-4o", OriginModel: "gpt-4o"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(upstream)),
		},
	)
	require.Nil(t, err)

	return w.Body.String()
}

// claudeBlockInputs returns the text or the arguments written into each block.
func claudeBlockInputs(t *testing.T, body string) []string {
	t.Helper()

	var blocks []string

	for line := range strings.SplitSeq(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}

		var event struct {
			Type  string `json:"type"`
			Index int    `json:"index"`
			Delta struct {
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
		}

		require.NoError(t, json.Unmarshal([]byte(data), &event))

		switch event.Type {
		case "content_block_start":
			blocks = append(blocks, "")
		case "content_block_delta":
			require.Less(t, event.Index, len(blocks))
			blocks[event.Index] += event.Delta.Text + event.Delta.PartialJSON
		}
	}

	return blocks
}

func TestClaudeStreamHandlerKeepsInterleavedToolArguments(t *testing.T) {
	const (
		paris = `{"city":"Paris"}`
		cet   = `{"tz":"CET"}`
	)

	var (
		openA  = toolDelta("0", "a", `"{\"city\":"`)
		openB  = toolDelta("1", "b", `"{\"tz\":"`)
		closeA = toolDelta("0", "", `"\"Paris\"}"`)
		closeB = toolDelta("1", "", `"\"CET\"}"`)
		text   = chatDelta(`{"content":"wait"}`)
	)

	for name, tc := range map[string]struct {
		upstream string
		want     []string
	}{
		"interleaved indexes": {openA + openB + closeA + closeB, []string{paris, cet}},
		"text between argument pieces": {
			openA + text + closeA,
			[]string{paris, "wait"},
		},
		"content and arguments in one delta": {
			openA + chatDelta(`{"content":"wait","tool_calls":[{"index":0,`+
				`"function":{"arguments":"\"Paris\"}"}}]}`),
			[]string{paris, "wait"},
		},
		"sequential tools": {openA + closeA + openB + closeB, []string{paris, cet}},
		"tool without arguments": {
			toolDelta("0", "a", `""`) + openB + closeB,
			[]string{"", cet},
		},
	} {
		t.Run(name, func(t *testing.T) {
			body := claudeStreamOf(t, tc.upstream+chatToolsFinished)

			claudeStreamTrace(t, body)
			assert.Equal(t, tc.want, claudeBlockInputs(t, body))
		})
	}
}

func TestClaudeStreamHandlerSendsQueuedBlocksBeforeTheError(t *testing.T) {
	// the stream is cut while the first tool call is still open
	body := claudeStreamOf(t,
		toolDelta("0", "a", `"{\"city\":"`)+toolDelta("1", "b", `"{\"tz\":"`))

	claudeStreamTrace(t, body)
	assert.Equal(t, []string{`{"city":`, `{"tz":`}, claudeBlockInputs(t, body))
	assert.Greater(
		t,
		strings.Index(body, "event: error"),
		strings.LastIndex(body, "content_block_stop"),
	)
}
