package patch_test

import (
	"testing"

	"github.com/bytedance/sonic/ast"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/labring/aiproxy/core/relay/plugin/patch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A body that is not valid JSON is left as it is: a patch may add a member,
// and adding one to a node that carries a syntax error would crash.
func TestApplyPatches_LeavesMalformedBodyUntouched(t *testing.T) {
	t.Parallel()

	malformed := []byte(`{"model":"gpt-4o",` + "\x01" + `:1}`)

	t.Run("user patch", func(t *testing.T) {
		t.Parallel()

		m := meta.NewMeta(nil, mode.ChatCompletions, "gpt-4o", coremodel.ModelConfig{})
		out, modified, err := patch.NewPatchPlugin().ApplyPatches(malformed, m, &patch.Config{
			UserPatches: []patch.PatchRule{{Operations: []patch.PatchOperation{{
				Op:    patch.OpSet,
				Key:   "stream_options",
				Value: map[string]any{"include_usage": true},
			}}}},
		})

		require.NoError(t, err)
		assert.False(t, modified)
		assert.Equal(t, malformed, out)
	})

	t.Run("lazy patch", func(t *testing.T) {
		t.Parallel()

		m := meta.NewMeta(nil, mode.ChatCompletions, "gpt-4o", coremodel.ModelConfig{})
		patch.AddLazyPatch(
			m,
			patch.PatchOperation{
				Op: patch.OpFunction,
				Function: func(root *ast.Node) (bool, error) {
					_, err := root.Set("stream", ast.NewBool(true))

					return true, err
				},
			},
		)
		out, modified, err := patch.NewPatchPlugin().ApplyPatches(malformed, m, &patch.Config{})

		require.NoError(t, err)
		assert.False(t, modified)
		assert.Equal(t, malformed, out)
	})
}
