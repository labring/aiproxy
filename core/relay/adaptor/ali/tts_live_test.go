package ali_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/ali"
	"github.com/labring/aiproxy/core/relay/controller"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

// TestAliTTSLive is opt-in: it reads credentials in memory from an existing dev
// channel and runs the local production relay against that channel's upstream.
// It never saves or changes the dev gateway's channels/models and never logs keys.
func TestAliTTSLive(t *testing.T) {
	envFile := os.Getenv("AIPROXY_TTS_DEV_ENV_FILE")
	channelID := os.Getenv("AIPROXY_TTS_LIVE_CHANNEL_ID")

	if envFile == "" || channelID == "" {
		t.Skip(
			"set AIPROXY_TTS_DEV_ENV_FILE and AIPROXY_TTS_LIVE_CHANNEL_ID for paid live TTS checks",
		)
	}

	env, err := godotenv.Read(envFile)
	require.NoError(t, err)

	_, err = strconv.Atoi(channelID)
	require.NoError(t, err)

	// #nosec G704 -- This opt-in test uses an operator-provided dev API endpoint.
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		strings.TrimRight(env["AIPROXY_API_ENDPOINT"], "/")+"/api/channel/"+channelID,
		nil,
	)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env["AIPROXY_API_TOKEN"])

	// #nosec G704 -- Only the operator-provided dev endpoint is requested.
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)

	var channel struct {
		Success bool `json:"success"`
		Data    struct {
			Key           string            `json:"key"`
			BaseURL       string            `json:"base_url"`
			ProxyURL      string            `json:"proxy_url"`
			Type          model.ChannelType `json:"type"`
			SkipTLSVerify bool              `json:"skip_tls_verify"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&channel))
	require.True(t, channel.Success)
	require.NotEmpty(t, channel.Data.Key)
	require.Equal(t, model.ChannelTypeAli, channel.Data.Type)

	cases := []struct {
		model          string
		voice          string
		streamFormat   string
		wantZeroOutput bool
	}{
		{
			model:        "qwen-audio-3.1-tts-flash",
			voice:        "longanlingxin_v3.1",
			streamFormat: "sse",
		},
		{
			model:          "qwen-audio-3.1-tts-plus",
			voice:          "longanlingxin_v3.1",
			streamFormat:   "sse",
			wantZeroOutput: true,
		},
		{model: "cosyvoice-v2", voice: "longxiaochun_v2", wantZeroOutput: true},
		{model: "sambert-v1", voice: "zhinan", wantZeroOutput: true},
	}

	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			ch := model.Channel{
				Key:           channel.Data.Key,
				BaseURL:       channel.Data.BaseURL,
				ProxyURL:      channel.Data.ProxyURL,
				Type:          channel.Data.Type,
				SkipTLSVerify: channel.Data.SkipTLSVerify,
			}
			mt := meta.NewMeta(&ch, mode.AudioSpeech, tc.model, model.ModelConfig{})
			mt.RequestTimeout = 30 * time.Second

			body := map[string]any{
				"model":           tc.model,
				"voice":           tc.voice,
				"input":           "你好，这是一条语音合成测试。",
				"response_format": "mp3",
			}
			if tc.streamFormat != "" {
				body["stream_format"] = tc.streamFormat
			}

			rawBody, err := json.Marshal(body)
			require.NoError(t, err)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			httpReq := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(string(rawBody)),
			)
			httpReq.Header.Set("Content-Type", "application/json")
			c.Request = httpReq

			start := time.Now()
			result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
			require.Nil(t, relayErr)
			require.Equal(t, http.StatusOK, recorder.Code)

			rawResp := recorder.Body.Bytes()
			require.Greater(t, len(rawResp), 256)
			require.Positive(t, int64(result.Usage.TotalTokens))

			if tc.wantZeroOutput {
				require.Zero(t, int64(result.Usage.OutputTokens))
			} else {
				require.Positive(t, int64(result.Usage.OutputTokens))
			}

			if tc.streamFormat == "sse" {
				require.Contains(t, string(rawResp), `"type":"speech.audio.done"`)
				require.Contains(t, string(rawResp), `"input_tokens":`)
				require.Contains(t, string(rawResp), `"output_tokens":`)
			} else {
				require.Equal(t, "audio/mpeg", recorder.Header().Get("Content-Type"))
			}

			t.Logf(
				"model=%s voice=%s stream_format=%s bytes=%d input=%d output=%d total=%d elapsed=%s",
				tc.model,
				tc.voice,
				tc.streamFormat,
				len(rawResp),
				result.Usage.InputTokens,
				result.Usage.OutputTokens,
				result.Usage.TotalTokens,
				time.Since(start).Round(time.Millisecond),
			)
		})
	}
}
