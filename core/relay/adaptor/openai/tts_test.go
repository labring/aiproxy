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

func TestTTSHandlerUsageType(t *testing.T) {
	t.Parallel()

	t.Run("non-stream upstream wrapped as sse emits characters usage", func(t *testing.T) {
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
		assert.Contains(t, body, `"usage":{"type":"characters","characters":11}`)
		assert.NotContains(t, body, `"input_tokens"`)
	})

	t.Run("upstream sse untyped tokens normalized to tokens usage", func(t *testing.T) {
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
			`"usage":{"type":"tokens","input_tokens":12,"output_tokens":52,"total_tokens":64}`,
		)
		assert.NotContains(t, body, `"characters"`)
	})

	t.Run("upstream sse characters usage preserved for chained proxy", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		mt := meta.NewMeta(nil, mode.AudioSpeech, "qwen-audio-3.1-tts-plus", model.ModelConfig{})
		mt.RequestUsage.InputTokens = 10

		sseBody := strings.Join([]string{
			`data: {"type":"speech.audio.delta","audio":"AQID"}`,
			"",
			`data: {"type":"speech.audio.done","usage":{"type":"characters","characters":42}}`,
			"",
		}, "\n")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := openai.TTSHandler(mt, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 42, result.Usage.InputTokens)
		assert.EqualValues(t, 0, result.Usage.OutputTokens)
		assert.EqualValues(t, 42, result.Usage.TotalTokens)

		body := recorder.Body.String()
		assert.Contains(t, body, `"usage":{"type":"characters","characters":42}`)
		assert.NotContains(t, body, `"input_tokens"`)
	})

	t.Run(
		"upstream sse without done usage emits characters fallback before DONE",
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
			assert.EqualValues(t, 7, result.Usage.TotalTokens)

			body := recorder.Body.String()
			audioDoneIdx := strings.Index(body, `"usage":{"type":"characters","characters":7}`)
			streamDoneIdx := strings.Index(body, "data: [DONE]")

			assert.Greater(t, audioDoneIdx, -1)
			assert.Greater(t, streamDoneIdx, audioDoneIdx)
		},
	)
}
