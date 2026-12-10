//nolint:testpackage
package openai

import (
	"testing"

	"github.com/labring/aiproxy/core/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The chunk is parsed from the scanner buffer, which the next Scan
// overwrites: the ID the chunk reports must own its bytes.
func TestChunkIDOwnsItsBytes(t *testing.T) {
	t.Parallel()

	buf := []byte(`{"id":"chatcmpl-abc123","choices":[]}`)

	node, err := common.GetJSONNodeNoCopy(buf)
	require.NoError(t, err)

	id := chunkID(&node)
	require.Equal(t, "chatcmpl-abc123", id)

	// The next scan writes another chunk into the same buffer.
	copy(buf, []byte(`{"id":"chatcmpl-xxxxxx","choices":[]}`))

	assert.Equal(t, "chatcmpl-abc123", id)
}
