package hopscotch_test

import (
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/hopscotch"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestSupportMode(t *testing.T) {
	a := &hopscotch.Adaptor{}

	for _, m := range []mode.Mode{
		mode.ChatCompletions,
		mode.Embeddings,
		mode.Anthropic,
	} {
		require.True(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})))
	}

	for _, m := range []mode.Mode{
		mode.Completions,
		mode.Rerank,
		mode.ImagesGenerations,
		mode.AudioSpeech,
	} {
		require.False(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})))
	}
}

func TestDefaultBaseURL(t *testing.T) {
	var a adaptor.Adaptor = &hopscotch.Adaptor{}

	require.Equal(t, "https://api.hopscotchlabs.ai/v1", a.DefaultBaseURL())
}
