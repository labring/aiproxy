package minimax_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/minimax"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertTTSRequestFractionalSpeed(t *testing.T) {
	for _, tc := range []struct {
		speed string
		want  float64
	}{
		{speed: "1.5", want: 1.5},
		{speed: "0.75", want: 0.75},
		{speed: `"0.75"`, want: 0.75},
	} {
		t.Run(tc.speed, func(t *testing.T) {
			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(
					`{"input":"Hello","voice":"male-qn-qingse","speed":`+tc.speed+`}`,
				),
			)
			req.Header.Set("Content-Type", "application/json")

			m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
			result, err := minimax.ConvertTTSRequest(m, req)
			require.NoError(t, err)

			var body struct {
				VoiceSetting struct {
					Speed float64 `json:"speed"`
				} `json:"voice_setting"`
			}

			require.NoError(t, json.NewDecoder(result.Body).Decode(&body))
			assert.Equal(t, tc.want, body.VoiceSetting.Speed)
		})
	}
}

func TestTTSHandlerUsage(t *testing.T) {
	t.Parallel()

	audioHex := hex.EncodeToString([]byte("minimax-audio"))
	audioB64 := base64.StdEncoding.EncodeToString([]byte("minimax-audio"))

	t.Run("stream sse emits characters as input_tokens with zero output", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
		m.Set("stream_format", "sse")
		m.RequestUsage.InputTokens = 5

		sseBody := "data: {\"data\":{\"audio\":\"" + audioHex +
			"\",\"status\":2},\"extra_info\":{\"usage_characters\":19}}\n\ndata: [DONE]\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := minimax.TTSHandler(m, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 19, result.Usage.InputTokens)
		assert.EqualValues(t, 0, result.Usage.OutputTokens)
		assert.EqualValues(t, 19, result.Usage.TotalTokens)

		body := recorder.Body.String()
		assert.Contains(t, body, audioB64)
		assert.Contains(t, body, `"usage":{"input_tokens":19,"output_tokens":0,"total_tokens":19}`)
	})

	t.Run("non-stream json wrapped as sse emits characters as input_tokens", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
		m.Set("stream_format", "sse")
		m.RequestUsage.InputTokens = 5

		jsonBody := `{"data":{"audio":"` + audioHex +
			`","status":2},"extra_info":{"audio_format":"wav","usage_characters":14}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(jsonBody)),
		}

		result, err := minimax.TTSHandler(m, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 14, result.Usage.InputTokens)
		assert.EqualValues(t, 0, result.Usage.OutputTokens)
		assert.EqualValues(t, 14, result.Usage.TotalTokens)

		body := recorder.Body.String()
		assert.Contains(t, body, audioB64)
		assert.Contains(t, body, `"usage":{"input_tokens":14,"output_tokens":0,"total_tokens":14}`)
	})
}

func TestTTSHandlerStreamErrors(t *testing.T) {
	t.Parallel()

	audioHex := hex.EncodeToString([]byte("minimax-audio"))
	audioB64 := base64.StdEncoding.EncodeToString([]byte("minimax-audio"))

	t.Run(
		"non-200 stream response with base_resp returns mapped error and zero usage",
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

			m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
			m.Set("stream_format", "sse")
			m.RequestUsage.InputTokens = 12

			resp := &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body: io.NopCloser(
					strings.NewReader(
						`{"base_resp":{"status_code":1002,"status_msg":"rate limit exceeded"}}`,
					),
				),
			}

			result, err := minimax.TTSHandler(m, c, resp)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
			assert.Contains(t, err.Error(), "rate limit exceeded")
			assert.EqualValues(t, 0, result.Usage.InputTokens)
			assert.EqualValues(t, 0, result.Usage.TotalTokens)
			assert.Empty(t, recorder.Body.String())
		},
	)

	t.Run("non-200 stream response with plain text preserves status code", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
		m.RequestUsage.InputTokens = 12

		resp := &http.Response{
			StatusCode: http.StatusBadGateway,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("upstream bad gateway")),
		}

		result, err := minimax.TTSHandler(m, c, resp)
		require.NotNil(t, err)
		assert.Equal(t, http.StatusBadGateway, err.StatusCode())
		assert.EqualValues(t, 0, result.Usage.InputTokens)
		assert.Empty(t, recorder.Body.String())
	})

	t.Run(
		"stream chunk base_resp error before audio returns error without billing",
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

			m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
			m.Set("stream_format", "sse")
			m.RequestUsage.InputTokens = 15

			sseBody := "data: {\"base_resp\":{\"status_code\":1008,\"status_msg\":\"insufficient balance\"}}\n\n"
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseBody)),
			}

			result, err := minimax.TTSHandler(m, c, resp)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusPaymentRequired, err.StatusCode())
			assert.Contains(t, err.Error(), "insufficient balance")
			assert.EqualValues(t, 0, result.Usage.InputTokens)
			assert.EqualValues(t, 0, result.Usage.TotalTokens)
			assert.Empty(t, recorder.Body.String())
		},
	)

	t.Run(
		"mid-stream base_resp error after audio forwards sse error and omits done",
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

			m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
			m.Set("stream_format", "sse")
			m.RequestUsage.InputTokens = 5

			sseBody := "data: {\"data\":{\"audio\":\"" + audioHex + "\",\"status\":1}}\n\n" +
				"data: {\"base_resp\":{\"status_code\":1000,\"status_msg\":\"internal upstream failure\"}}\n\n"
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseBody)),
			}

			_, err := minimax.TTSHandler(m, c, resp)
			require.Nil(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, audioB64)
			assert.Contains(t, body, "internal upstream failure")
			assert.NotContains(t, body, "speech.audio.done")
		},
	)
}

func TestTTSHandlerStreamKeepsRequestedAudioFormat(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/audio/speech",
		nil,
	)

	m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
	m.Set("audio_format", "mp3")
	m.RequestUsage.InputTokens = 5

	// mp3 frames are not recognisable by content sniffing
	mp3Hex := hex.EncodeToString([]byte{0xFF, 0xFB, 0x90, 0x00, 0x00, 0x00, 0x00, 0x00})
	streamBody := "data: {\"data\":{\"audio\":\"" + mp3Hex + "\",\"status\":2}}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(streamBody)),
	}

	_, err := minimax.TTSHandler(m, c, resp)
	require.Nil(t, err)

	assert.Equal(t, "audio/mp3", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "\xff\xfb\x90\x00\x00\x00\x00\x00", recorder.Body.String())
}

func TestTTSHandlerStreamCleanEOF(t *testing.T) {
	t.Parallel()

	audioHex := hex.EncodeToString([]byte("minimax-audio"))
	audioB64 := base64.StdEncoding.EncodeToString([]byte("minimax-audio"))

	t.Run("empty stream before audio returns bad gateway without billing", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
		m.Set("stream_format", "sse")
		m.RequestUsage.InputTokens = 10

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}

		result, err := minimax.TTSHandler(m, c, resp)
		require.NotNil(t, err)
		assert.Equal(t, http.StatusBadGateway, err.StatusCode())
		assert.EqualValues(t, 0, result.Usage.InputTokens)
		assert.Empty(t, recorder.Body.String())
	})

	for _, tc := range []struct {
		name     string
		body     string
		complete bool
	}{
		{
			name: "cut mid-stream after audio",
			body: "data: {\"data\":{\"audio\":\"" + audioHex + "\",\"status\":1}}\n\n",
		},
		{
			name:     "status 2 without [DONE]",
			body:     "data: {\"data\":{\"audio\":\"" + audioHex + "\",\"status\":2}}\n\n",
			complete: true,
		},
		{
			name:     "[DONE] without status 2",
			body:     "data: {\"data\":{\"audio\":\"" + audioHex + "\",\"status\":1}}\n\ndata: [DONE]\n\n",
			complete: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			m := meta.NewMeta(nil, mode.AudioSpeech, "speech-02-hd", model.ModelConfig{})
			m.Set("stream_format", "sse")
			m.RequestUsage.InputTokens = 5

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}

			_, err := minimax.TTSHandler(m, c, resp)
			require.Nil(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, audioB64)

			if tc.complete {
				assert.Contains(t, body, "speech.audio.done")
				assert.NotContains(t, body, `"error"`)
			} else {
				assert.Contains(t, body, `"error"`)
				assert.Contains(t, body, "upstream_error")
				assert.NotContains(t, body, "speech.audio.done")
			}
		})
	}
}
