package ali_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/ali"
	"github.com/labring/aiproxy/core/relay/controller"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertTTSRequestRate(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		speedJSON string
		wantRate  float64
	}{
		{name: "omitted", wantRate: 1},
		{name: "explicit", speedJSON: `,"speed":1.25`, wantRate: 1.25},
		{name: "below minimum", speedJSON: `,"speed":0`, wantRate: 0.5},
		{name: "above maximum", speedJSON: `,"speed":3`, wantRate: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const modelName = "cosyvoice-v2"

			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(
					`{"model":"cosyvoice-v2","input":"hello","voice":"longxiaochun"`+tt.speedJSON+`}`,
				),
			)
			req.Header.Set("Content-Type", "application/json")

			m := meta.NewMeta(nil, mode.AudioSpeech, modelName, model.ModelConfig{})

			result, err := ali.ConvertTTSRequest(m, req)
			require.NoError(t, err)

			rawBody, err := io.ReadAll(result.Body)
			require.NoError(t, err)

			var message ali.TTSMessage
			require.NoError(t, json.Unmarshal(rawBody, &message))
			require.NotNil(t, message.Payload.Parameters)

			assert.Equal(t, tt.wantRate, message.Payload.Parameters.Rate)
			assert.Equal(t, "longxiaochun", message.Payload.Parameters.Voice)
			assert.Equal(t, "duplex", message.Header.Streaming)
			assert.Contains(t, string(rawBody), `"input":{}`)
		})
	}
}

func TestConvertTTSRequestProtocols(t *testing.T) {
	t.Parallel()

	t.Run("qwen-audio-3.1-tts-plus duplex with voice and instructions", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"qwen-audio-3.1-tts-plus","input":"你好世界","voice":"longanlingxin_v3.1","response_format":"mp3","sample_rate":24000,"instructions":"温柔轻快"}`,
			),
		)
		req.Header.Set("Content-Type", "application/json")

		m := meta.NewMeta(nil, mode.AudioSpeech, "qwen-audio-3.1-tts-plus", model.ModelConfig{})
		result, err := ali.ConvertTTSRequest(m, req)
		require.NoError(t, err)

		rawBody, err := io.ReadAll(result.Body)
		require.NoError(t, err)

		var msg ali.TTSMessage
		require.NoError(t, json.Unmarshal(rawBody, &msg))
		require.NotNil(t, msg.Payload.Parameters)
		require.NotNil(t, msg.Payload.Input)

		assert.Equal(t, "run-task", msg.Header.Action)
		assert.Equal(t, "duplex", msg.Header.Streaming)
		assert.NotEmpty(t, msg.Header.TaskID)
		assert.Equal(t, "qwen-audio-3.1-tts-plus", msg.Payload.Model)
		assert.Equal(t, "longanlingxin_v3.1", msg.Payload.Parameters.Voice)
		assert.Equal(t, "mp3", msg.Payload.Parameters.Format)
		assert.Equal(t, 24000, msg.Payload.Parameters.SampleRate)
		assert.Equal(t, "温柔轻快", msg.Payload.Parameters.Instruction)
		assert.False(t, msg.Payload.Parameters.WordTimestampEnabled)
		assert.False(t, msg.Payload.Parameters.PhonemeTimestampEnabled)
		assert.Empty(t, msg.Payload.Input.Text)
		assert.Contains(t, string(rawBody), `"input":{}`)
		assert.NotContains(t, string(rawBody), `"word_timestamp_enabled"`)
		assert.NotContains(t, string(rawBody), `"phoneme_timestamp_enabled"`)
	})

	t.Run("duplex opus format and fallback voice from model config", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"cosyvoice-v2","input":"hi","response_format":"opus","instruction":"平静"}`,
			),
		)
		req.Header.Set("Content-Type", "application/json")

		cfg := model.ModelConfig{
			Config: model.NewModelConfig(
				model.WithModelConfigSupportVoices([]string{"longxiaochun_v2"}),
			),
		}
		m := meta.NewMeta(nil, mode.AudioSpeech, "cosyvoice-v2", cfg)
		result, err := ali.ConvertTTSRequest(m, req)
		require.NoError(t, err)

		var msg ali.TTSMessage
		require.NoError(t, json.NewDecoder(result.Body).Decode(&msg))
		require.NotNil(t, msg.Payload.Parameters)
		assert.Equal(t, "longxiaochun_v2", msg.Payload.Parameters.Voice)
		assert.Equal(t, "opus", msg.Payload.Parameters.Format)
		assert.Equal(t, "平静", msg.Payload.Parameters.Instruction)
	})

	t.Run("sambert-v1 legacy out streaming rewrites model name", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"sambert-v1","input":"你好","voice":"zhiqi","response_format":"mp3"}`,
			),
		)
		req.Header.Set("Content-Type", "application/json")

		m := meta.NewMeta(nil, mode.AudioSpeech, "sambert-v1", model.ModelConfig{})
		result, err := ali.ConvertTTSRequest(m, req)
		require.NoError(t, err)

		var msg ali.TTSMessage
		require.NoError(t, json.NewDecoder(result.Body).Decode(&msg))
		require.NotNil(t, msg.Payload.Parameters)
		require.NotNil(t, msg.Payload.Input)

		assert.Equal(t, "out", msg.Header.Streaming)
		assert.Equal(t, "sambert-zhiqi-v1", msg.Payload.Model)
		assert.Equal(t, "你好", msg.Payload.Input.Text)
		assert.Empty(t, msg.Payload.Parameters.Voice)
		assert.Equal(t, "mp3", msg.Payload.Parameters.Format)
		assert.True(t, msg.Payload.Parameters.WordTimestampEnabled)
		assert.True(t, msg.Payload.Parameters.PhonemeTimestampEnabled)
	})

	t.Run("sambert-v1 defaults voice to zhinan and rejects opus format", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(`{"model":"sambert-v1","input":"你好","response_format":"opus"}`),
		)
		req.Header.Set("Content-Type", "application/json")

		m := meta.NewMeta(nil, mode.AudioSpeech, "sambert-v1", model.ModelConfig{})
		result, err := ali.ConvertTTSRequest(m, req)
		require.NoError(t, err)

		var msg ali.TTSMessage
		require.NoError(t, json.NewDecoder(result.Body).Decode(&msg))
		require.NotNil(t, msg.Payload.Parameters)
		assert.Equal(t, "sambert-zhinan-v1", msg.Payload.Model)
		assert.Equal(t, "wav", msg.Payload.Parameters.Format)
	})

	t.Run("explicit sambert voice model preserves name", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(`{"model":"sambert-zhiqi-v1","input":"你好"}`),
		)
		req.Header.Set("Content-Type", "application/json")

		m := meta.NewMeta(nil, mode.AudioSpeech, "sambert-zhiqi-v1", model.ModelConfig{})
		result, err := ali.ConvertTTSRequest(m, req)
		require.NoError(t, err)

		var msg ali.TTSMessage
		require.NoError(t, json.NewDecoder(result.Body).Decode(&msg))
		assert.Equal(t, "out", msg.Header.Streaming)
		assert.Equal(t, "sambert-zhiqi-v1", msg.Payload.Model)
	})
}

func TestTTSRelayDuplexAndSambertEndToEnd(t *testing.T) {
	t.Parallel()

	t.Run(
		"qwen-audio-3.1-tts-plus duplex flow and cumulative character usage",
		func(t *testing.T) {
			t.Parallel()

			longText := strings.Repeat("你好世界！", 500) // 2500 runes -> 2 continue-task frames
			wantAudio := []byte("ID3-chunk-1-audio-chunk-2")

			upstream := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, "/api-ws/v1/inference", r.URL.Path)
					assert.Equal(t, "Bearer channel-key", r.Header.Get("Authorization"))
					assert.Equal(t, "enable", r.Header.Get("X-Dashscope-Datainspection"))

					conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
					require.NoError(t, err)

					defer conn.Close()

					_, rawRun, err := conn.ReadMessage()
					require.NoError(t, err)
					assert.Contains(t, string(rawRun), `"input":{}`)

					var runMsg ali.TTSMessage
					require.NoError(t, json.Unmarshal(rawRun, &runMsg))
					require.NotNil(t, runMsg.Payload.Parameters)
					assert.Equal(t, "run-task", runMsg.Header.Action)
					assert.Equal(t, "duplex", runMsg.Header.Streaming)
					assert.Equal(t, "qwen-audio-3.1-tts-plus", runMsg.Payload.Model)
					assert.Equal(t, "longanlingxin_v3.1", runMsg.Payload.Parameters.Voice)
					assert.Equal(t, "mp3", runMsg.Payload.Parameters.Format)

					taskID := runMsg.Header.TaskID
					require.NotEmpty(t, taskID)

					require.NoError(t, conn.WriteJSON(ali.TTSMessage{
						Header: ali.TTSHeader{Event: "task-started", TaskID: taskID},
					}))

					var (
						gotText        strings.Builder
						continueFrames int
					)

					for {
						_, rawFrame, err := conn.ReadMessage()
						require.NoError(t, err)

						var frame ali.TTSMessage
						require.NoError(t, json.Unmarshal(rawFrame, &frame))
						assert.Equal(t, taskID, frame.Header.TaskID)
						assert.Equal(t, "duplex", frame.Header.Streaming)
						assert.Nil(t, frame.Payload.Parameters)

						if frame.Header.Action == "continue-task" {
							require.NotNil(t, frame.Payload.Input)
							gotText.WriteString(frame.Payload.Input.Text)

							continueFrames++

							continue
						}

						assert.Equal(t, "finish-task", frame.Header.Action)
						assert.Contains(t, string(rawFrame), `"input":{}`)

						break
					}

					assert.Equal(t, 2, continueFrames)
					assert.Equal(t, longText, gotText.String())

					require.NoError(
						t,
						conn.WriteMessage(websocket.BinaryMessage, []byte("ID3-chunk-1-")),
					)
					require.NoError(
						t,
						conn.WriteMessage(
							websocket.TextMessage,
							[]byte(
								`{"header":{"event":"result-generated"},"payload":{"usage":{"characters":1000}}}`,
							),
						),
					)
					require.NoError(
						t,
						conn.WriteMessage(websocket.BinaryMessage, []byte("audio-chunk-2")),
					)
					require.NoError(
						t,
						conn.WriteMessage(
							websocket.TextMessage,
							[]byte(
								`{"header":{"event":"result-generated"},"payload":{"usage":{"characters":5000}}}`,
							),
						),
					)
					require.NoError(
						t,
						conn.WriteMessage(
							websocket.TextMessage,
							[]byte(
								`{"header":{"event":"task-finished"},"payload":{"output":{},"usage":null}}`,
							),
						),
					)

					// Keep reading until the client closes to avoid close-handshake races.
					for {
						if _, _, err := conn.ReadMessage(); err != nil {
							return
						}
					}
				}),
			)
			defer upstream.Close()

			reqPayload, err := json.Marshal(map[string]any{
				"model":           "qwen-audio-3.1-tts-plus",
				"voice":           "longanlingxin_v3.1",
				"input":           longText,
				"response_format": "mp3",
			})
			require.NoError(t, err)

			mt := meta.NewMeta(
				&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
				mode.AudioSpeech,
				"qwen-audio-3.1-tts-plus",
				model.ModelConfig{},
			)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				bytes.NewReader(reqPayload),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
			require.Nil(t, relayErr)
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, "audio/mpeg", recorder.Header().Get("Content-Type"))
			assert.Equal(t, wantAudio, recorder.Body.Bytes())
			assert.EqualValues(t, 5000, result.Usage.InputTokens)
			assert.EqualValues(t, 5000, result.Usage.TotalTokens)
		},
	)

	t.Run(
		"token billed duplex model populates input and audio output tokens",
		func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
					require.NoError(t, err)

					defer conn.Close()

					var runMsg ali.TTSMessage
					require.NoError(t, conn.ReadJSON(&runMsg))
					require.NoError(t, conn.WriteJSON(ali.TTSMessage{
						Header: ali.TTSHeader{Event: "task-started", TaskID: runMsg.Header.TaskID},
					}))

					for {
						var frame ali.TTSMessage
						require.NoError(t, conn.ReadJSON(&frame))

						if frame.Header.Action == "finish-task" {
							break
						}
					}

					require.NoError(
						t,
						conn.WriteMessage(websocket.BinaryMessage, []byte("opus-data")),
					)
					require.NoError(
						t,
						conn.WriteMessage(
							websocket.TextMessage,
							[]byte(
								`{"header":{"event":"task-finished"},"payload":{"usage":{"input_tokens":18,"output_tokens":420,"total_tokens":438}}}`,
							),
						),
					)

					for {
						if _, _, err := conn.ReadMessage(); err != nil {
							return
						}
					}
				}),
			)
			defer upstream.Close()

			mt := meta.NewMeta(
				&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
				mode.AudioSpeech,
				"qwen-audio-3.1-tts-flash",
				model.ModelConfig{},
			)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(
					`{"model":"qwen-audio-3.1-tts-flash","voice":"longanhuan_v3.1","input":"hello","response_format":"opus"}`,
				),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
			require.Nil(t, relayErr)
			assert.Equal(t, "audio/opus", recorder.Header().Get("Content-Type"))
			assert.Equal(t, []byte("opus-data"), recorder.Body.Bytes())
			assert.EqualValues(t, 18, result.Usage.InputTokens)
			assert.EqualValues(t, 420, result.Usage.OutputTokens)
			assert.EqualValues(t, 420, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, 438, result.Usage.TotalTokens)
		},
	)

	t.Run("sambert-v1 single-turn streaming out preserves compatibility", func(t *testing.T) {
		t.Parallel()

		upstream := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				require.NoError(t, err)

				defer conn.Close()

				var runMsg ali.TTSMessage
				require.NoError(t, conn.ReadJSON(&runMsg))
				assert.Equal(t, "out", runMsg.Header.Streaming)
				assert.Equal(t, "sambert-zhinan-v1", runMsg.Payload.Model)
				require.NotNil(t, runMsg.Payload.Input)
				assert.Equal(t, "你好", runMsg.Payload.Input.Text)

				require.NoError(t, conn.WriteJSON(ali.TTSMessage{
					Header: ali.TTSHeader{Event: "task-started", TaskID: runMsg.Header.TaskID},
				}))
				require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("wav-bytes")))
				require.NoError(
					t,
					conn.WriteMessage(
						websocket.TextMessage,
						[]byte(
							`{"header":{"event":"task-finished"},"payload":{"usage":{"characters":2}}}`,
						),
					),
				)

				// Ensure no unexpected continue-task / finish-task arrives before close.
				_, unexpected, err := conn.ReadMessage()
				assert.Error(
					t,
					err,
					"unexpected client message in sambert mode: %s",
					string(unexpected),
				)
			}),
		)
		defer upstream.Close()

		mt := meta.NewMeta(
			&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
			mode.AudioSpeech,
			"sambert-v1",
			model.ModelConfig{},
		)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(`{"model":"sambert-v1","input":"你好","voice":"zhinan"}`),
		)
		c.Request.Header.Set("Content-Type", "application/json")

		result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
		require.Nil(t, relayErr)
		assert.Equal(t, "audio/wav", recorder.Header().Get("Content-Type"))
		assert.Equal(t, []byte("wav-bytes"), recorder.Body.Bytes())
		assert.EqualValues(t, 2, result.Usage.InputTokens)
		assert.EqualValues(t, 2, result.Usage.TotalTokens)
	})
}

func TestTTSSSEResponseAndTaskFailed(t *testing.T) {
	t.Parallel()

	t.Run("sse emits audio delta and speech.audio.done on task-finished", func(t *testing.T) {
		t.Parallel()

		upstream := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				require.NoError(t, err)

				defer conn.Close()

				var runMsg ali.TTSMessage
				require.NoError(t, conn.ReadJSON(&runMsg))
				require.NoError(t, conn.WriteJSON(ali.TTSMessage{
					Header: ali.TTSHeader{Event: "task-started", TaskID: runMsg.Header.TaskID},
				}))

				for {
					var frame ali.TTSMessage
					require.NoError(t, conn.ReadJSON(&frame))

					if frame.Header.Action == "finish-task" {
						break
					}
				}

				require.NoError(
					t,
					conn.WriteMessage(websocket.BinaryMessage, []byte("hello-audio")),
				)
				require.NoError(
					t,
					conn.WriteMessage(
						websocket.TextMessage,
						[]byte(
							`{"header":{"event":"task-finished"},"payload":{"usage":{"characters":12}}}`,
						),
					),
				)

				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}),
		)
		defer upstream.Close()

		mt := meta.NewMeta(
			&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
			mode.AudioSpeech,
			"qwen-audio-3.1-tts-plus",
			model.ModelConfig{},
		)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello","stream_format":"sse"}`,
			),
		)
		c.Request.Header.Set("Content-Type", "application/json")

		result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
		require.Nil(t, relayErr)
		assert.EqualValues(t, 12, result.Usage.InputTokens)

		body := recorder.Body.String()
		assert.Contains(t, body, `"type":"speech.audio.delta"`)
		assert.Contains(t, body, base64.StdEncoding.EncodeToString([]byte("hello-audio")))
		assert.Contains(t, body, `"type":"speech.audio.done"`)
		assert.Contains(t, body, `"usage":{"input_tokens":12,"output_tokens":0,"total_tokens":12}`)
	})

	t.Run("sse reports task-failed after audio as an error", func(t *testing.T) {
		t.Parallel()

		upstream := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				require.NoError(t, err)

				defer conn.Close()

				var runMsg ali.TTSMessage
				require.NoError(t, conn.ReadJSON(&runMsg))
				require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("audio")))
				require.NoError(t, conn.WriteMessage(
					websocket.TextMessage,
					[]byte(
						`{"header":{"event":"task-failed","error_code":"InternalError","error_message":"synthesis failed"}}`,
					),
				))

				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}),
		)
		defer upstream.Close()

		mt := meta.NewMeta(
			&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
			mode.AudioSpeech,
			"qwen-audio-3.1-tts-plus",
			model.ModelConfig{},
		)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello","stream_format":"sse"}`,
			),
		)
		c.Request.Header.Set("Content-Type", "application/json")

		_, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
		require.Nil(t, relayErr)

		body := recorder.Body.String()
		assert.Contains(t, body, `"type":"speech.audio.delta"`)
		assert.Contains(t, body, "synthesis failed")
		assert.NotContains(t, body, `"type":"speech.audio.done"`)
	})

	t.Run("dual usage payload respects token vs character billed models", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name            string
			modelName       string
			modelConfig     model.ModelConfig
			wantUsageJSON   string
			wantInput       int64
			wantOutput      int64
			wantAudioOutput int64
			wantTotal       int64
		}{
			{
				name:            "qwen-audio-3.1-tts-flash emits token usage",
				modelName:       "qwen-audio-3.1-tts-flash",
				wantUsageJSON:   `"usage":{"input_tokens":22,"output_tokens":52,"total_tokens":74}`,
				wantInput:       22,
				wantOutput:      52,
				wantAudioOutput: 52,
				wantTotal:       74,
			},
			{
				name:            "qwen-audio-3.1-tts-plus emits characters as input_tokens with zero output",
				modelName:       "qwen-audio-3.1-tts-plus",
				wantUsageJSON:   `"usage":{"input_tokens":42,"output_tokens":0,"total_tokens":42}`,
				wantInput:       42,
				wantOutput:      0,
				wantAudioOutput: 0,
				wantTotal:       42,
			},
			{
				name:      "configured audio output price prefers token usage",
				modelName: "qwen-audio-custom-tts",
				modelConfig: model.ModelConfig{
					Price: model.Price{
						InputPrice:       1.5,
						AudioOutputPrice: 12,
					},
				},
				wantUsageJSON:   `"usage":{"input_tokens":22,"output_tokens":52,"total_tokens":74}`,
				wantInput:       22,
				wantOutput:      52,
				wantAudioOutput: 52,
				wantTotal:       74,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				upstream := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
						require.NoError(t, err)

						defer conn.Close()

						var runMsg ali.TTSMessage
						require.NoError(t, conn.ReadJSON(&runMsg))
						require.NoError(t, conn.WriteJSON(ali.TTSMessage{
							Header: ali.TTSHeader{
								Event:  "task-started",
								TaskID: runMsg.Header.TaskID,
							},
						}))

						for {
							var frame ali.TTSMessage
							require.NoError(t, conn.ReadJSON(&frame))

							if frame.Header.Action == "finish-task" {
								break
							}
						}

						require.NoError(
							t,
							conn.WriteMessage(websocket.BinaryMessage, []byte("audio-data")),
						)
						require.NoError(
							t,
							conn.WriteMessage(
								websocket.TextMessage,
								[]byte(
									`{"header":{"event":"task-finished"},"payload":{"usage":{"characters":42,"input_tokens":22,"output_tokens":52,"total_tokens":74}}}`,
								),
							),
						)

						for {
							if _, _, err := conn.ReadMessage(); err != nil {
								return
							}
						}
					}),
				)
				defer upstream.Close()

				payload, err := json.Marshal(map[string]any{
					"model":         tc.modelName,
					"voice":         "longanlingxin_v3.1",
					"input":         "hello",
					"stream_format": "sse",
				})
				require.NoError(t, err)

				mt := meta.NewMeta(
					&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
					mode.AudioSpeech,
					tc.modelName,
					tc.modelConfig,
				)
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequestWithContext(
					t.Context(),
					http.MethodPost,
					"/v1/audio/speech",
					bytes.NewReader(payload),
				)
				c.Request.Header.Set("Content-Type", "application/json")

				result, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
				require.Nil(t, relayErr)
				assert.EqualValues(t, tc.wantInput, result.Usage.InputTokens)
				assert.EqualValues(t, tc.wantOutput, result.Usage.OutputTokens)
				assert.EqualValues(t, tc.wantAudioOutput, result.Usage.AudioOutputTokens)
				assert.EqualValues(t, tc.wantTotal, result.Usage.TotalTokens)

				body := recorder.Body.String()
				assert.Contains(t, body, tc.wantUsageJSON)
			})
		}
	})

	for _, streamFormat := range []string{"", "sse"} {
		t.Run(
			"task-failed invalid voice returns 400 stream_format="+streamFormat,
			func(t *testing.T) {
				t.Parallel()

				upstream := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
						require.NoError(t, err)

						defer conn.Close()

						var runMsg ali.TTSMessage
						require.NoError(t, conn.ReadJSON(&runMsg))
						require.NoError(
							t,
							conn.WriteMessage(
								websocket.TextMessage,
								[]byte(
									`{"header":{"event":"task-failed","error_code":"InvalidParameter","error_message":"Request voice is invalid!"}}`,
								),
							),
						)

						for {
							if _, _, err := conn.ReadMessage(); err != nil {
								return
							}
						}
					}),
				)
				defer upstream.Close()

				payload, err := json.Marshal(map[string]any{
					"model":           "qwen-audio-3.1-tts-plus",
					"voice":           "bad_voice",
					"input":           "hello",
					"response_format": "mp3",
					"stream_format":   streamFormat,
				})
				require.NoError(t, err)

				mt := meta.NewMeta(
					&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
					mode.AudioSpeech,
					"qwen-audio-3.1-tts-plus",
					model.ModelConfig{},
				)
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequestWithContext(
					t.Context(),
					http.MethodPost,
					"/v1/audio/speech",
					bytes.NewReader(payload),
				)
				c.Request.Header.Set("Content-Type", "application/json")

				_, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
				require.NotNil(t, relayErr)
				assert.Equal(t, http.StatusBadRequest, relayErr.StatusCode())
				assert.Empty(t, recorder.Header().Get("Content-Type"))

				errJSON, err := relayErr.MarshalJSON()
				require.NoError(t, err)
				assert.Contains(t, string(errJSON), "Request voice is invalid!")
				assert.Contains(t, string(errJSON), "InvalidParameter")
			},
		)
	}
}

func TestTTSWebSocketCancellationAndHandshakeErrors(t *testing.T) {
	t.Parallel()

	t.Run("client cancellation closes websocket promptly", func(t *testing.T) {
		t.Parallel()

		upstream := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()

				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}),
		)
		defer upstream.Close()

		mt := meta.NewMeta(
			&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
			mode.AudioSpeech,
			"qwen-audio-3.1-tts-plus",
			model.ModelConfig{},
		)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)

		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()

		req := httptest.NewRequestWithContext(
			ctx,
			http.MethodPost,
			"/v1/audio/speech",
			strings.NewReader(
				`{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello"}`,
			),
		)
		req.Header.Set("Content-Type", "application/json")
		c.Request = req

		start := time.Now()
		_, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
		require.NotNil(t, relayErr)
		assert.Less(t, time.Since(start), 2*time.Second)
	})

	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests} {
		t.Run("handshake "+http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(
						w,
						`{"code":"UpstreamError","message":"tts upgrade rejected"}`,
					)
				}),
			)
			defer upstream.Close()

			mt := meta.NewMeta(
				&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
				mode.AudioSpeech,
				"qwen-audio-3.1-tts-plus",
				model.ModelConfig{},
			)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(
					`{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello"}`,
				),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			_, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
			require.NotNil(t, relayErr)
			assert.Equal(t, status, relayErr.StatusCode())

			errJSON, err := relayErr.MarshalJSON()
			require.NoError(t, err)
			assert.Contains(t, string(errJSON), "UpstreamError")
			assert.Contains(t, string(errJSON), "tts upgrade rejected")
		})
	}
}

func TestTTSDoResponseMidStreamError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		streamFormat string
		sendAudio    bool
		failMode     string
		wantErr      bool
		wantBody     string
		wantContains []string
		wantMissing  []string
		wantCT       string
	}{
		{
			name:         "sse read error after audio",
			streamFormat: "sse",
			sendAudio:    true,
			failMode:     "close",
			wantErr:      false,
			wantContains: []string{`"type":"speech.audio.delta"`, "ali_wss_read_msg_failed"},
			wantMissing:  []string{`"type":"speech.audio.done"`},
		},
		{
			name:         "sse unmarshal error after audio",
			streamFormat: "sse",
			sendAudio:    true,
			failMode:     "bad_json",
			wantErr:      false,
			wantContains: []string{`"type":"speech.audio.delta"`, "ali_wss_read_msg_failed"},
			wantMissing:  []string{`"type":"speech.audio.done"`},
		},
		{
			name:      "binary read error after audio",
			sendAudio: true,
			failMode:  "close",
			wantErr:   false,
			wantBody:  "audio",
			wantCT:    "audio/wav",
		},
		{
			name:      "binary unmarshal error after audio",
			sendAudio: true,
			failMode:  "bad_json",
			wantErr:   false,
			wantBody:  "audio",
			wantCT:    "audio/wav",
		},
		{
			name:      "binary task-failed after audio",
			sendAudio: true,
			failMode:  "task_failed",
			wantErr:   false,
			wantBody:  "audio",
			wantCT:    "audio/wav",
		},
		{
			name:      "pre-audio read error returns adaptor error",
			sendAudio: false,
			failMode:  "close",
			wantErr:   true,
		},
		{
			name:      "pre-audio unmarshal error returns adaptor error",
			sendAudio: false,
			failMode:  "bad_json",
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
					require.NoError(t, err)

					defer conn.Close()

					var runMsg ali.TTSMessage
					require.NoError(t, conn.ReadJSON(&runMsg))

					if tc.sendAudio {
						require.NoError(
							t,
							conn.WriteMessage(websocket.BinaryMessage, []byte("audio")),
						)
					}

					switch tc.failMode {
					case "close":
						return
					case "bad_json":
						require.NoError(
							t,
							conn.WriteMessage(websocket.TextMessage, []byte("{invalid")),
						)
					case "task_failed":
						require.NoError(
							t,
							conn.WriteMessage(
								websocket.TextMessage,
								[]byte(
									`{"header":{"event":"task-failed","error_code":"InternalError","error_message":"synthesis failed"}}`,
								),
							),
						)
					}

					for {
						if _, _, err := conn.ReadMessage(); err != nil {
							return
						}
					}
				}),
			)
			defer upstream.Close()

			mt := meta.NewMeta(
				&model.Channel{BaseURL: upstream.URL, Key: "channel-key"},
				mode.AudioSpeech,
				"qwen-audio-3.1-tts-plus",
				model.ModelConfig{},
			)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)

			reqBody := `{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello"}`
			if tc.streamFormat != "" {
				reqBody = `{"model":"qwen-audio-3.1-tts-plus","voice":"longanlingxin_v3.1","input":"hello","stream_format":"` + tc.streamFormat + `"}`
			}

			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(reqBody),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			_, _, relayErr := controller.DoHelper(&ali.Adaptor{}, c, mt, nil)
			if tc.wantErr {
				require.NotNil(t, relayErr)
				assert.Equal(t, http.StatusInternalServerError, relayErr.StatusCode())
				assert.Empty(t, recorder.Body.String())

				return
			}

			require.Nil(t, relayErr)

			body := recorder.Body.String()
			if tc.wantBody != "" {
				assert.Equal(t, tc.wantBody, body)
			}

			if tc.wantCT != "" {
				assert.Equal(t, tc.wantCT, recorder.Header().Get("Content-Type"))
			}

			for _, s := range tc.wantContains {
				assert.Contains(t, body, s)
			}

			for _, s := range tc.wantMissing {
				assert.NotContains(t, body, s)
			}
		})
	}
}
