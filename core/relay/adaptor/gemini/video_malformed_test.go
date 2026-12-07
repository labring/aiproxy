package gemini_test

import (
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeVideoRequestRewriteRejectsMalformedBody(t *testing.T) {
	t.Parallel()

	// The rewrite adds a member, which would crash on a body that carries a
	// syntax error behind the members read first.
	_, err := gemini.EnsureNativeVideoPersonGenerationAllowAllForTest(
		[]byte(`{"model":"veo-2","instances":[{"prompt":"a cat"}],` + "\x01" + `:1}`),
	)
	require.Error(t, err)

	body, err := gemini.EnsureNativeVideoPersonGenerationAllowAllForTest(
		[]byte(`{"model":"veo-2","instances":[{"prompt":"a cat"}]}`),
	)
	require.NoError(t, err)
	assert.JSONEq(
		t,
		`{"model":"veo-2","instances":[{"prompt":"a cat"}],"parameters":{"personGeneration":"allow_all"}}`,
		string(body),
	)
}
