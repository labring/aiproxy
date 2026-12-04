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

func TestTTSHandlerUsageType(t *testing.T) {
	t.Parallel()

	audioHex := hex.EncodeToString([]byte("minimax-audio"))
	audioB64 := base64.StdEncoding.EncodeToString([]byte("minimax-audio"))

	t.Run("stream sse emits characters usage", func(t *testing.T) {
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
		assert.Contains(t, body, `"usage":{"type":"characters","characters":19}`)
		assert.NotContains(t, body, `"input_tokens"`)
	})

	t.Run("non-stream json wrapped as sse emits characters usage", func(t *testing.T) {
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
		assert.Contains(t, body, `"usage":{"type":"characters","characters":14}`)
		assert.NotContains(t, body, `"input_tokens"`)
	})
}
