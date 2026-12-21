package anthropic_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestThinkingSamplingParams(t *testing.T) {
	const claudeModel = "claude-sonnet-4-5-20250929"

	tests := []struct {
		name        string
		channelType model.ChannelType
		originModel string
		actualModel string
		thinking    string
		sampling    string
		want        map[string]any
	}{
		{
			name:        "enabled drops temperature, top_k and low top_p",
			channelType: model.ChannelTypeAnthropic,
			originModel: claudeModel,
			actualModel: claudeModel,
			thinking:    `{"type":"enabled","budget_tokens":2048}`,
			sampling:    `"temperature":0.5,"top_k":5,"top_p":0.5`,
			want:        map[string]any{},
		},
		{
			name:        "adaptive drops top_k and keeps high top_p",
			channelType: model.ChannelTypeAnthropic,
			originModel: claudeModel,
			actualModel: claudeModel,
			thinking:    `{"type":"adaptive"}`,
			sampling:    `"top_k":5,"top_p":0.99`,
			want:        map[string]any{"top_p": 0.99},
		},
		{
			name:        "disabled keeps temperature and top_k",
			channelType: model.ChannelTypeAnthropic,
			originModel: claudeModel,
			actualModel: claudeModel,
			thinking:    `{"type":"disabled"}`,
			sampling:    `"temperature":0.5,"top_k":5`,
			want:        map[string]any{"temperature": 0.5, "top_k": float64(5)},
		},
		{
			name:        "aws inference profile drops top_k and low top_p",
			channelType: model.ChannelTypeAWS,
			originModel: claudeModel,
			actualModel: "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc",
			thinking:    `{"type":"enabled","budget_tokens":2048}`,
			sampling:    `"top_k":5,"top_p":0.5`,
			want:        map[string]any{},
		},
		{
			name:        "other model on an anthropic channel keeps top_k and top_p",
			channelType: model.ChannelTypeAnthropic,
			originModel: "qwen3-max",
			actualModel: "qwen3-max",
			thinking:    `{"type":"enabled","budget_tokens":2048}`,
			sampling:    `"top_k":20,"top_p":0.8`,
			want:        map[string]any{"top_k": float64(20), "top_p": 0.8},
		},
		{
			name:        "claude name mapped to qwen on an ali channel keeps top_k and top_p",
			channelType: model.ChannelTypeAli,
			originModel: claudeModel,
			actualModel: "qwen3-max",
			thinking:    `{"type":"enabled","budget_tokens":2048}`,
			sampling:    `"top_k":20,"top_p":0.8`,
			want:        map[string]any{"top_k": float64(20), "top_p": 0.8},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &meta.Meta{
				ActualModel: tt.actualModel,
				OriginModel: tt.originModel,
				Mode:        mode.Anthropic,
				Channel:     meta.ChannelMeta{Type: tt.channelType},
			}

			body := `{"model":"` + tt.originModel + `","max_tokens":4096,` +
				`"messages":[{"role":"user","content":"hello"}],` +
				`"thinking":` + tt.thinking + `,` + tt.sampling + `}`

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/messages",
				strings.NewReader(body),
			)
			require.NoError(t, err)

			data, err := anthropic.ConvertRequestToBytes(m, req)
			require.NoError(t, err)

			var converted map[string]any
			require.NoError(t, sonic.Unmarshal(data, &converted))

			got := map[string]any{}

			for _, key := range []string{"temperature", "top_k", "top_p"} {
				if value, ok := converted[key]; ok {
					got[key] = value
				}
			}

			assert.Equal(t, tt.want, got)
		})
	}
}
