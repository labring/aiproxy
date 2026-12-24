package martllm_test

import (
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/martllm"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestSupportMode(t *testing.T) {
	a := &martllm.Adaptor{}

	for _, m := range []mode.Mode{
		mode.ChatCompletions,
		mode.Embeddings,
		mode.Anthropic,
	} {
		require.True(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})), m.String())
	}

	// Image and speech results are links that need the MartLLM key, so
	// they are not relayed.
	for _, m := range []mode.Mode{
		mode.Completions,
		mode.Responses,
		mode.Rerank,
		mode.ImagesGenerations,
		mode.ImagesEdits,
		mode.AudioSpeech,
		mode.AudioTranscription,
	} {
		require.False(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})), m.String())
	}
}

func TestDefaultBaseURL(t *testing.T) {
	var a adaptor.Adaptor = &martllm.Adaptor{}

	require.Equal(t, "https://api.martllm.com/v1", a.DefaultBaseURL())
}

func TestRegistered(t *testing.T) {
	require.Equal(t, "martllm", model.ChannelTypeMartLLM.String())

	a, ok := registry.Get(model.ChannelTypeMartLLM)
	require.True(t, ok)
	require.IsType(t, &martllm.Adaptor{}, a)
}
