package ollama_test

import (
	"io"
	"testing"

	"github.com/labring/aiproxy/core/internal/testutil"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/ollama"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestJSONStability(t *testing.T) {
	first := testutil.RequireStableRequestJSON(t, func() ([]byte, error) {
		m := meta.NewMeta(
			&model.Channel{Type: model.ChannelTypeOllama},
			mode.ChatCompletions,
			"example-model",
			model.ModelConfig{},
		)

		result, err := ollama.ConvertRequest(
			m,
			testutil.NewJSONRequest(t, "/api/chat", testutil.OpenAIToolRequestJSON),
		)
		if err != nil {
			return nil, err
		}

		return io.ReadAll(result.Body)
	})

	// Ollama keeps the tool arguments as an object instead of a JSON string.
	require.Contains(t, first, `"arguments":{"area":{"east":1,"west":2},"zone":"north"}`)
	require.Contains(
		t,
		first,
		`"parameters":{`+testutil.StableToolSchema+`,"required":["zone"],"type":"object"}`,
	)
}
