//nolint:testpackage
package ali

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertPreHandlerModified runs a pre handler that tracks its changes and
// checks that the reported flag says whether the node's content changed.
func assertPreHandlerModified(t *testing.T, handler openai.PreHandler, body string) bool {
	t.Helper()

	node, err := common.GetJSONNodeNoCopy([]byte(body))
	require.NoError(t, err)

	var (
		before any
		after  any
	)
	require.NoError(t, sonic.UnmarshalString(body, &before))

	modified, err := handler(&meta.Meta{}, &node)
	require.NoError(t, err)

	encoded, err := node.MarshalJSON()
	require.NoError(t, err)
	require.NoError(t, sonic.Unmarshal(encoded, &after))

	assert.Equal(t,
		!reflect.DeepEqual(before, after),
		modified,
		"the modified flag must say whether the content changed")

	return modified
}

func TestPatchQwenCacheCreationUsageReportsModified(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		body     string
		modified bool
	}{
		"no prompt tokens details": {
			body: `{"usage":{"prompt_tokens":1}}`,
		},
		"canonical count already present": {
			body: `{"usage":{"prompt_tokens":1,"prompt_tokens_details":{"cache_creation_input_tokens":5,"cache_write_tokens":0}}}`,
		},
		"creation count only": {
			body:     `{"usage":{"prompt_tokens":1,"prompt_tokens_details":{"cache_creation_input_tokens":5}}}`,
			modified: true,
		},
		"negative creation count": {
			body: `{"usage":{"prompt_tokens":1,"prompt_tokens_details":{"cache_creation_input_tokens":-1}}}`,
		},
		"stream chunk without usage": {
			body: `{"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			modified := assertPreHandlerModified(t, patchQwenCacheCreationUsage, tt.body)
			assert.Equal(t, tt.modified, modified)
		})
	}
}

// The handler is only attached to multimodal embedding models, whose
// responses it always rewrites, so it does not track what it changed.
func TestMultimodalEmbeddingPreHandlerAlwaysReportsModified(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"output embeddings":       `{"output":{"embeddings":[{"embedding":[0.1]}]},"usage":{"input_tokens":3}}`,
		"response without output": `{"usage":{"input_tokens":3}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			node, err := common.GetJSONNodeNoCopy([]byte(body))
			require.NoError(t, err)

			modified, err := multimodalEmbeddingPreHandler(&meta.Meta{}, &node)
			require.NoError(t, err)
			assert.True(t, modified)
		})
	}
}

func TestMultimodalEmbeddingPreHandlerRewritesResponse(t *testing.T) {
	t.Parallel()

	node, err := common.GetJSONNodeNoCopy([]byte(
		`{"output":{"embeddings":[{"embedding":[0.1]}]},"usage":{"input_tokens":3}}`,
	))
	require.NoError(t, err)

	_, err = multimodalEmbeddingPreHandler(&meta.Meta{}, &node)
	require.NoError(t, err)

	after, err := node.MarshalJSON()
	require.NoError(t, err)

	var got struct {
		Object string `json:"object"`
		Data   []struct {
			Object    string    `json:"object"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Output json.RawMessage `json:"output"`
	}
	require.NoError(t, sonic.Unmarshal(after, &got))
	assert.Equal(t, "list", got.Object)
	assert.Len(t, got.Data, 1)
	assert.Equal(t, "embedding", got.Data[0].Object)
	assert.Empty(t, got.Output)
}
