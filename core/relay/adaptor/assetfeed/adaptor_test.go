package assetfeed_test

import (
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/assetfeed"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestSupportMode(t *testing.T) {
	a := &assetfeed.Adaptor{}

	for _, m := range []mode.Mode{mode.Embeddings, mode.Rerank} {
		require.True(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})))
	}

	require.False(
		t,
		a.SupportMode(meta.NewMeta(nil, mode.ChatCompletions, "m", model.ModelConfig{})),
	)
}

func TestDefaultBaseURL(t *testing.T) {
	var a adaptor.Adaptor = &assetfeed.Adaptor{}

	require.Equal(t, "https://api.assetfeed.com/api/v1/models", a.DefaultBaseURL())
}
