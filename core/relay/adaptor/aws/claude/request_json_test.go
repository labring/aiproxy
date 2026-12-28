package aws_test

import (
	"testing"

	"github.com/labring/aiproxy/core/internal/testutil"
	coremodel "github.com/labring/aiproxy/core/model"
	awsa "github.com/labring/aiproxy/core/relay/adaptor/aws/claude"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestJSONStability(t *testing.T) {
	adaptor := &awsa.Adaptor{}

	convert := func(requestMode mode.Mode, path, request string) func() ([]byte, error) {
		return func() ([]byte, error) {
			m := meta.NewMeta(nil, requestMode, "claude-sonnet-4-5", coremodel.ModelConfig{})

			if _, err := adaptor.ConvertRequest(
				m,
				nil,
				testutil.NewJSONRequest(t, path, request),
			); err != nil {
				return nil, err
			}

			converted, _ := m.Get(awsa.ConvertedRequest)

			body, _ := converted.([]byte)

			return body, nil
		}
	}

	t.Run("Chat Completions", func(t *testing.T) {
		first := testutil.RequireStableRequestJSON(
			t,
			convert(
				mode.ChatCompletions,
				"/v1/chat/completions",
				testutil.OpenAIToolRequestJSON,
			),
		)
		require.Contains(t, first, testutil.StableToolInput)
		require.Contains(
			t,
			first,
			`"input_schema":{`+testutil.StableToolSchema+`,"required":["zone"],"type":"object"}`,
		)
	})

	t.Run("Gemini", func(t *testing.T) {
		first := testutil.RequireStableRequestJSON(
			t,
			convert(
				mode.Gemini,
				"/v1beta/models/example:generateContent",
				testutil.GeminiToolRequestJSON,
			),
		)
		require.Contains(t, first, testutil.StableToolResponse)
		require.Contains(t, first, testutil.StableToolInput)
	})
}
