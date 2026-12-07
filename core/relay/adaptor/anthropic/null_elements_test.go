package anthropic_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

// A null message, tool, content or part carries nothing to convert, so it is
// skipped instead of being dereferenced.
func TestConvertersSkipNullElements(t *testing.T) {
	t.Parallel()

	t.Run("openai messages and tools", func(t *testing.T) {
		t.Parallel()

		m := meta.NewMeta(
			&model.Channel{},
			mode.ChatCompletions,
			"claude-sonnet-4-20250514",
			model.ModelConfig{},
		)
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			strings.NewReader(`{"model":"claude-sonnet-4-20250514",`+
				`"messages":[null,{"role":"user","content":"hi"}],`+
				`"tools":[null,{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]}`),
		)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.Len(t, claudeReq.Messages, 1)
		require.Len(t, claudeReq.Tools, 1)
	})

	t.Run("gemini contents and parts", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1beta/models/claude-sonnet-4-20250514:generateContent",
			strings.NewReader(`{"systemInstruction":{"parts":[{"text":"system"},null]},`+
				`"contents":[null,{"role":"user","parts":[{"text":"hi"}]},`+
				`{"role":"model","parts":[null,{"text":"hello"}]}]}`),
		)

		claudeReq, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
			ActualModel: "claude-sonnet-4-20250514",
			OriginModel: "claude-sonnet-4-20250514",
			Mode:        mode.Gemini,
		}, req)
		require.NoError(t, err)
		require.Len(t, claudeReq.System, 1)
		require.Len(t, claudeReq.Messages, 2)
	})
}
