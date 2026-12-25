package trustedrouter_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/trustedrouter"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestSupportMode(t *testing.T) {
	a := &trustedrouter.Adaptor{}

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
	var a adaptor.Adaptor = &trustedrouter.Adaptor{}

	require.Equal(t, "https://api.trustedrouter.com/v1", a.DefaultBaseURL())
}

func TestSetupRequestHeader(t *testing.T) {
	a := &trustedrouter.Adaptor{}
	m := meta.NewMeta(
		&model.Channel{Key: "trustedrouter-test-key"},
		mode.ChatCompletions,
		"m",
		model.ModelConfig{},
	)

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		a.DefaultBaseURL()+"/chat/completions",
		nil,
	)
	require.NoError(t, err)
	require.NoError(t, a.SetupRequestHeader(m, nil, nil, req))

	require.Equal(t, "Bearer trustedrouter-test-key", req.Header.Get("Authorization"))
	require.Equal(t, "AI Proxy", req.Header.Get("X-Title"))
}
