package gemini_test

import (
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLTrimsBaseURLTrailingSlash(t *testing.T) {
	t.Parallel()

	requestURL, err := (&gemini.Adaptor{}).GetRequestURL(
		meta.NewMeta(
			&model.Channel{BaseURL: "https://proxy.example.com/gemini/"},
			mode.ChatCompletions,
			"gemini-2.5-flash",
			model.ModelConfig{},
		),
		nil,
		nil,
	)

	require.NoError(t, err)
	require.Equal(
		t,
		"https://proxy.example.com/gemini/v1beta/models/gemini-2.5-flash:generateContent",
		requestURL.URL,
	)
}
