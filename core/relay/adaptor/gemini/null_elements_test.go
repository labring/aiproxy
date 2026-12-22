package gemini_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forwardGeminiResponse runs a response handler against an upstream body.
func forwardGeminiResponse(
	t *testing.T,
	handler geminiStreamHandler,
	requestMode mode.Mode,
	body string,
	stream bool,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	if stream {
		resp.Header = http.Header{"Content-Type": {"text/event-stream"}}
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	result, err := handler(&meta.Meta{Mode: requestMode, OriginModel: "gemini-2.5-pro"}, c, resp)

	return recorder, result, err
}

// A null candidate or part carries nothing to convert, so the handlers skip it
// instead of dereferencing it.
func TestHandlersSkipNullElements(t *testing.T) {
	t.Parallel()

	const (
		usage = `,"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}`
		image = `{"inlineData":{"mimeType":"image/png","data":"aGk="}}`
		audio = `{"inlineData":{"mimeType":"audio/wav","data":"aGk="}}`
	)

	for name, body := range map[string]string{
		"candidate": `{"candidates":[null,{"content":{"role":"model","parts":[{"text":"hi"}]},` +
			`"finishReason":"STOP"}]` + usage + `}`,
		"part": `{"candidates":[{"content":{"role":"model","parts":[null,{"text":"hi"}]},` +
			`"finishReason":"STOP"}]` + usage + `}`,
	} {
		for _, handler := range []struct {
			name    string
			handler geminiStreamHandler
			mode    mode.Mode
		}{
			{name: "openai", handler: gemini.Handler, mode: mode.ChatCompletions},
			{name: "claude", handler: gemini.ClaudeHandler, mode: mode.Anthropic},
			{name: "native", handler: gemini.NativeHandler, mode: mode.Gemini},
		} {
			t.Run(handler.name+" "+name, func(t *testing.T) {
				t.Parallel()

				w, result, err := forwardGeminiResponse(
					t,
					handler.handler,
					handler.mode,
					body,
					false,
				)
				require.Nil(t, err)
				assert.Contains(t, w.Body.String(), "hi")
				assert.EqualValues(t, 10, result.Usage.InputTokens)
				assert.EqualValues(t, 2, result.Usage.OutputTokens)
			})
		}
	}

	t.Run("stream", func(t *testing.T) {
		t.Parallel()

		stream := "data: " + `{"candidates":[null,{"content":{"role":"model","parts":[null,{"text":"hi"}]}}]}` +
			"\n\ndata: " + `{"candidates":[null,{"content":{"role":"model","parts":[null]},` +
			`"finishReason":"STOP"}]` + usage + "}\n\n"

		for _, handler := range []struct {
			name    string
			handler geminiStreamHandler
			mode    mode.Mode
		}{
			{name: "openai", handler: gemini.StreamHandler, mode: mode.ChatCompletions},
			{name: "claude", handler: gemini.ClaudeStreamHandler, mode: mode.Anthropic},
			{name: "native", handler: gemini.NativeStreamHandler, mode: mode.Gemini},
		} {
			t.Run(handler.name, func(t *testing.T) {
				t.Parallel()

				w, _, err := forwardGeminiResponse(t, handler.handler, handler.mode, stream, true)
				require.Nil(t, err)
				assert.Contains(t, w.Body.String(), "hi")
			})
		}
	})

	t.Run("image", func(t *testing.T) {
		t.Parallel()

		body := `{"candidates":[null,{"content":{"role":"model","parts":[null,` + image +
			`]},"finishReason":"STOP"}]}`

		w, _, err := forwardGeminiResponse(t, gemini.ImageHandler, mode.Gemini, body, false)
		require.Nil(t, err)

		var imageResponse relaymodel.ImageResponse

		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &imageResponse))
		require.Len(t, imageResponse.Data, 1)
		assert.Equal(t, "aGk=", imageResponse.Data[0].B64Json)

		w, _, err = forwardGeminiResponse(
			t, gemini.ImageHandler, mode.Gemini, "data: "+body+"\n\n", true,
		)
		require.Nil(t, err)
		assert.Contains(t, w.Body.String(), relaymodel.ImageStreamEventPartialImage)
		assert.Contains(t, w.Body.String(), relaymodel.ImageStreamEventCompleted)
	})

	t.Run("image without data", func(t *testing.T) {
		t.Parallel()

		_, _, err := forwardGeminiResponse(
			t,
			gemini.ImageHandler,
			mode.Gemini,
			`{"candidates":[null,{"content":{"role":"model","parts":[null,{"text":"blocked"}]},`+
				`"finishReason":"SAFETY"}]}`,
			false,
		)
		require.NotNil(t, err)
		assert.Contains(t, err.Error(), "finish_reason=SAFETY")
		assert.Contains(t, err.Error(), "blocked")
	})

	t.Run("tts", func(t *testing.T) {
		t.Parallel()

		w, _, err := forwardGeminiResponse(
			t,
			gemini.TTSHandler,
			mode.Gemini,
			`{"candidates":[null,{"content":{"role":"model","parts":[null,`+audio+`]}}]}`,
			false,
		)
		require.Nil(t, err)
		assert.Equal(t, "hi", w.Body.String())
	})
}
