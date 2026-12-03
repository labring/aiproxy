package doubaoaudio

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
		})
	}
}
