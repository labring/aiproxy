package minimax_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
