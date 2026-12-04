package openai_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTTSHandlerUsage(t *testing.T) {
	t.Parallel()

	t.Run(
		"non-stream upstream wrapped as sse emits input tokens with zero output",
		func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
			mt.Set("stream_format", "sse")
			mt.RequestUsage.InputTokens = 11

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"audio/mpeg"}},
				Body:       io.NopCloser(bytes.NewBufferString("raw-mp3")),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.Nil(t, err)
			assert.EqualValues(t, 11, result.Usage.InputTokens)
			assert.EqualValues(t, 0, result.Usage.OutputTokens)
			assert.EqualValues(t, 0, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, 11, result.Usage.TotalTokens)

			body := recorder.Body.String()
			assert.Contains(t, body, base64.StdEncoding.EncodeToString([]byte("raw-mp3")))
			assert.Contains(
				t,
				body,
				`"usage":{"input_tokens":11,"output_tokens":0,"total_tokens":11}`,
			)
		},
	)

	t.Run(
		"upstream sse token usage preserved and computes audio output tokens",
		func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "gpt-4o-mini-tts", model.ModelConfig{})
			mt.RequestUsage.InputTokens = 11

			sseBody := strings.Join([]string{
				`data: {"type":"speech.audio.delta","audio":"AQID"}`,
				"",
				`data: {"type":"speech.audio.done","usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}}`,
				"",
				`data: [DONE]`,
				"",
			}, "\n")
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseBody)),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.Nil(t, err)
			assert.EqualValues(t, 12, result.Usage.InputTokens)
			assert.EqualValues(t, 52, result.Usage.OutputTokens)
			assert.EqualValues(t, 52, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, 64, result.Usage.TotalTokens)

			body := recorder.Body.String()
			assert.Contains(
				t,
				body,
				`"usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}`,
			)
		},
	)

	t.Run("upstream sse total below input plus output is normalized", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		mt := meta.NewMeta(nil, mode.AudioSpeech, "gpt-4o-mini-tts", model.ModelConfig{})

		sseBody := strings.Join([]string{
			`data: {"type":"speech.audio.delta","audio":"AQID"}`,
			"",
			`data: {"type":"speech.audio.done","usage":{"input_tokens":12,"output_tokens":52,"total_tokens":20}}`,
			"",
			`data: [DONE]`,
			"",
		}, "\n")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := openai.TTSHandler(mt, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 64, result.Usage.TotalTokens)

		assert.Contains(
			t,
			recorder.Body.String(),
			`"usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}`,
		)
	})

	t.Run("upstream sse without done usage emits fallback before DONE", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
		mt.RequestUsage.InputTokens = 7

		sseBody := "data: {\"type\":\"speech.audio.delta\",\"audio\":\"AQID\"}\n\ndata: [DONE]\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := openai.TTSHandler(mt, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 7, result.Usage.InputTokens)
		assert.EqualValues(t, 0, result.Usage.OutputTokens)
		assert.EqualValues(t, 7, result.Usage.TotalTokens)

		body := recorder.Body.String()
		audioDoneIdx := strings.Index(
			body,
			`"usage":{"input_tokens":7,"output_tokens":0,"total_tokens":7}`,
		)
		streamDoneIdx := strings.Index(body, "data: [DONE]")

		assert.Greater(t, audioDoneIdx, -1)
		assert.Greater(t, streamDoneIdx, audioDoneIdx)
	})
}
