package ali_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/ali"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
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
			if err != nil {
				t.Fatalf("convert speech request: %v", err)
			}

			var message ali.TTSMessage
			if err := json.NewDecoder(result.Body).Decode(&message); err != nil {
				t.Fatalf("decode speech request: %v", err)
			}

			if rate := message.Payload.Parameters.Rate; rate != tt.wantRate {
				t.Errorf("rate = %v, want %v", rate, tt.wantRate)
			}
		})
	}
}
