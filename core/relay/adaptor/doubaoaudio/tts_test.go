//nolint:testpackage
package doubaoaudio

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestConvertTTSRequestEncoding(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name         string
		formatJSON   string
		wantEncoding string
	}{
		{name: "omitted", wantEncoding: "pcm"},
		{name: "mp3", formatJSON: `,"response_format":"mp3"`, wantEncoding: "mp3"},
		{name: "wav", formatJSON: `,"response_format":"wav"`, wantEncoding: "wav"},
		{name: "pcm", formatJSON: `,"response_format":"pcm"`, wantEncoding: "pcm"},
		{name: "uppercase", formatJSON: `,"response_format":"MP3"`, wantEncoding: "mp3"},
		{name: "padded", formatJSON: `,"response_format":" Opus "`, wantEncoding: "ogg_opus"},
		{name: "opus", formatJSON: `,"response_format":"opus"`, wantEncoding: "ogg_opus"},
		{name: "ogg_opus", formatJSON: `,"response_format":"ogg_opus"`, wantEncoding: "ogg_opus"},
		{name: "aac unsupported", formatJSON: `,"response_format":"aac"`, wantEncoding: "pcm"},
		{name: "flac unsupported", formatJSON: `,"response_format":"flac"`, wantEncoding: "pcm"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				strings.NewReader(
					`{"model":"doubao-tts","input":"hello","voice":"zh_female_cancan_mars_bigtts"`+tt.formatJSON+`}`,
				),
			)
			req.Header.Set("Content-Type", "application/json")

			m := meta.NewMeta(
				&model.Channel{Key: "app|token"},
				mode.AudioSpeech,
				"doubao-tts",
				model.ModelConfig{},
			)

			result, err := ConvertTTSRequest(m, req)
			require.NoError(t, err)

			raw, err := io.ReadAll(result.Body)
			require.NoError(t, err)
			require.Greater(t, len(raw), len(defaultHeader)+4)

			payload, err := gzipDecompress(raw[len(defaultHeader)+4:])
			require.NoError(t, err)

			var got DoubaoTTSRequest
			require.NoError(t, json.Unmarshal(payload, &got))
			require.Equal(t, tt.wantEncoding, got.Audio.Encoding)
			require.Equal(t, tt.wantEncoding, m.GetString("audio_encoding"))
		})
	}
}

func TestTTSDoResponseDeclaresEncoding(t *testing.T) {
	for _, tt := range []struct {
		encoding    string
		contentType string
	}{
		{encoding: "pcm", contentType: "audio/pcm"},
		{encoding: "mp3", contentType: "audio/mpeg"},
		{encoding: "wav", contentType: "audio/wav"},
		{encoding: "ogg_opus", contentType: "audio/opus"},
	} {
		t.Run(tt.encoding, func(t *testing.T) {
			conn := newTTSConn(t)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			m := meta.NewMeta(
				&model.Channel{Key: "app|token"},
				mode.AudioSpeech,
				"doubao-tts",
				model.ModelConfig{},
			)
			m.Set("ws_conn", conn)
			m.Set("audio_encoding", tt.encoding)

			_, err := TTSDoResponse(m, c, nil)
			require.NoError(t, err)
			require.Equal(t, tt.contentType, recorder.Header().Get("Content-Type"))
			require.Equal(t, ttsTestAudio, recorder.Body.String())
		})
	}
}

func TestTTSDoResponseSSEUsage(t *testing.T) {
	t.Parallel()

	conn := newTTSConn(t)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/audio/speech",
		nil,
	)

	m := meta.NewMeta(
		&model.Channel{Key: "app|token"},
		mode.AudioSpeech,
		"doubao-tts",
		model.ModelConfig{},
	)
	m.Set("ws_conn", conn)
	m.Set("stream_format", "sse")
	m.RequestUsage.InputTokens = 16

	result, err := TTSDoResponse(m, c, nil)
	require.Nil(t, err)
	require.EqualValues(t, 16, result.Usage.InputTokens)
	require.EqualValues(t, 0, result.Usage.OutputTokens)
	require.EqualValues(t, 16, result.Usage.TotalTokens)

	body := recorder.Body.String()
	require.Contains(t, body, `"type":"speech.audio.delta"`)
	require.Contains(t, body, `"usage":{"input_tokens":16,"output_tokens":0,"total_tokens":16}`)
}

const ttsTestAudio = "audio"

// newTTSConn serves one last audio frame of the binary protocol.
func newTTSConn(t *testing.T) *websocket.Conn {
	t.Helper()

	// audio-only server response (0xb) with a sequence number (flags 0x1);
	// a negative sequence marks the last frame
	message := append(
		[]byte{
			0x11, 0xb1, 0x11, 0x00,
			0xff, 0xff, 0xff, 0xff,
			0x00, 0x00, 0x00, byte(len(ttsTestAudio)),
		},
		ttsTestAudio...,
	)

	return newTTSConnWithFrames(t, message)
}

func newTTSConnWithFrames(t *testing.T, frames ...[]byte) *websocket.Conn {
	t.Helper()

	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		for _, frame := range frames {
			if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)

	conn, resp, err := websocket.DefaultDialer.DialContext(
		t.Context(),
		"ws"+strings.TrimPrefix(server.URL, "http"),
		nil,
	)
	require.NoError(t, err)
	resp.Body.Close()

	return conn
}

func TestTTSDoResponseMidStreamError(t *testing.T) {
	t.Parallel()

	// Non-last audio frame (positive sequence number 1).
	audioFrame := append(
		[]byte{
			0x11, 0xb1, 0x11, 0x00,
			0x00, 0x00, 0x00, 0x01,
			0x00, 0x00, 0x00, byte(len(ttsTestAudio)),
		},
		ttsTestAudio...,
	)

	// Error frame (message type 0xf) with error code 1001 and message "upstream error".
	const errMsg = "upstream error"

	errorFrame := append(
		[]byte{
			0x11, 0xf0, 0x10, 0x00,
			0x00, 0x00, 0x03, 0xe9,
			0x00, 0x00, 0x00, byte(len(errMsg)),
		},
		errMsg...,
	)

	t.Run("sse parse error after audio", func(t *testing.T) {
		t.Parallel()

		conn := newTTSConnWithFrames(t, audioFrame, errorFrame)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(
			&model.Channel{Key: "app|token"},
			mode.AudioSpeech,
			"doubao-tts",
			model.ModelConfig{},
		)
		m.Set("ws_conn", conn)
		m.Set("stream_format", "sse")
		m.RequestUsage.InputTokens = 16

		result, err := TTSDoResponse(m, c, nil)
		require.Nil(t, err)
		require.EqualValues(t, 16, result.Usage.InputTokens)

		body := recorder.Body.String()
		require.Contains(t, body, `"type":"speech.audio.delta"`)
		require.Contains(t, body, `"doubao_tts_parse_response_failed"`)
		require.NotContains(t, body, `"type":"speech.audio.done"`)
	})

	t.Run("sse read error after audio", func(t *testing.T) {
		t.Parallel()

		conn := newTTSConnWithFrames(t, audioFrame)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(
			&model.Channel{Key: "app|token"},
			mode.AudioSpeech,
			"doubao-tts",
			model.ModelConfig{},
		)
		m.Set("ws_conn", conn)
		m.Set("stream_format", "sse")
		m.RequestUsage.InputTokens = 16

		result, err := TTSDoResponse(m, c, nil)
		require.Nil(t, err)
		require.EqualValues(t, 16, result.Usage.InputTokens)

		body := recorder.Body.String()
		require.Contains(t, body, `"type":"speech.audio.delta"`)
		require.Contains(t, body, `"doubao_wss_read_msg_failed"`)
		require.NotContains(t, body, `"type":"speech.audio.done"`)
	})

	t.Run("binary error after audio", func(t *testing.T) {
		t.Parallel()

		conn := newTTSConnWithFrames(t, audioFrame, errorFrame)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(
			&model.Channel{Key: "app|token"},
			mode.AudioSpeech,
			"doubao-tts",
			model.ModelConfig{},
		)
		m.Set("ws_conn", conn)
		m.Set("audio_encoding", "mp3")

		_, err := TTSDoResponse(m, c, nil)
		require.Nil(t, err)
		require.Equal(t, "audio/mpeg", recorder.Header().Get("Content-Type"))
		require.Equal(t, ttsTestAudio, recorder.Body.String())
	})

	t.Run("error before audio still returned", func(t *testing.T) {
		t.Parallel()

		conn := newTTSConnWithFrames(t, errorFrame)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		m := meta.NewMeta(
			&model.Channel{Key: "app|token"},
			mode.AudioSpeech,
			"doubao-tts",
			model.ModelConfig{},
		)
		m.Set("ws_conn", conn)
		m.Set("audio_encoding", "mp3")

		_, err := TTSDoResponse(m, c, nil)
		require.NotNil(t, err)
		require.Empty(t, recorder.Body.String())
	})
}

func TestTTSDoResponseEmptyFrameBeforeError(t *testing.T) {
	t.Parallel()

	// Audio-only server response without a sequence number: an ACK, no audio.
	ackFrame := []byte{0x11, 0xb0, 0x11, 0x00}

	const errMsg = "upstream error"

	errorFrame := append(
		[]byte{
			0x11, 0xf0, 0x10, 0x00,
			0x00, 0x00, 0x03, 0xe9,
			0x00, 0x00, 0x00, byte(len(errMsg)),
		},
		errMsg...,
	)

	for _, streamFormat := range []string{"", "sse"} {
		t.Run("stream_format="+streamFormat, func(t *testing.T) {
			t.Parallel()

			conn := newTTSConnWithFrames(t, ackFrame, errorFrame)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			m := meta.NewMeta(
				&model.Channel{Key: "app|token"},
				mode.AudioSpeech,
				"doubao-tts",
				model.ModelConfig{},
			)
			m.Set("ws_conn", conn)
			m.Set("stream_format", streamFormat)
			m.Set("audio_encoding", "mp3")

			_, err := TTSDoResponse(m, c, nil)
			require.NotNil(t, err)
			require.False(t, c.Writer.Written())
			require.Empty(t, recorder.Body.String())
		})
	}
}
