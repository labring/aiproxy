//nolint:testpackage
package doubao

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertPreHandlerModified runs a pre handler on body and checks that the
// reported flag says exactly whether the node's content changed.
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

func TestHandlerPreHandlerReportsWhetherItModifiedTheNode(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		model    string
		body     string
		modified bool
	}{
		"regular model": {
			model: "doubao-seed-1-6",
			body:  `{"bot_usage":{"model_usage":[{"prompt_tokens":1}]}}`,
		},
		"bot model without bot usage": {
			model: "bot-123",
			body:  `{"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		},
		"bot model with bot usage": {
			model:    "bot-123",
			body:     `{"bot_usage":{"model_usage":[{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}]}}`,
			modified: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := meta.NewMeta(nil, mode.ChatCompletions, tt.model, coremodel.ModelConfig{})

			websearchCount := int64(0)

			handler := openai.PreHandler(func(_ *meta.Meta, node *ast.Node) (bool, error) {
				return handlerPreHandler(m, node, &websearchCount)
			})

			assert.Equal(t, tt.modified, assertPreHandlerModified(t, handler, tt.body))
		})
	}
}

func TestEmbeddingPreHandlerReportsModified(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		body     string
		modified bool
	}{
		"data is an array": {
			body: `{"data":[{"object":"embedding","index":0,"embedding":[0.1]}]}`,
		},
		"data is an object": {
			body:     `{"data":{"embedding":[0.1]}}`,
			modified: true,
		},
		"no data": {
			body: `{"object":"list"}`,
		},
		"object without embedding": {
			body: `{"data":{"index":0}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			modified := assertPreHandlerModified(t, embeddingPreHandler, tt.body)
			assert.Equal(t, tt.modified, modified)
		})
	}
}

// A chunk is read lazily, so a syntax error behind the members read so far
// only surfaces as an error node. Adding usage to such a chunk would crash,
// so the error is reported instead.
func TestHandlerPreHandlerReportsMalformedChunk(t *testing.T) {
	t.Parallel()

	m := meta.NewMeta(nil, mode.ChatCompletions, "bot-123", coremodel.ModelConfig{})
	websearchCount := int64(0)

	node, err := common.GetJSONNodeNoCopy(
		[]byte(`{"bot_usage":{"model_usage":[{"prompt_tokens":1}]},` + "\x01" + `:1}`),
	)
	require.NoError(t, err)

	modified, err := handlerPreHandler(m, &node, &websearchCount)

	assert.False(t, modified)
	assert.Error(t, err)
}

// The stream handler drops the chunk its pre handler rejects, so a malformed
// chunk of a bot model neither crashes the handler nor reaches the client.
func TestStreamHandlerSkipsMalformedChunkOfBotModel(t *testing.T) {
	t.Parallel()

	const (
		malformed = `{"bot_usage":{"model_usage":[{"prompt_tokens":1}]},` + "\x01" + `:1}`
		content   = `{"id":"chatcmpl-1","model":"bot-123","choices":[{"index":0,"delta":{"content":"hi"}}]}`
	)

	mt := meta.NewMeta(nil, mode.ChatCompletions, "bot-123", coremodel.ModelConfig{})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	websearchCount := int64(0)

	_, err := openai.StreamHandler(mt, c, &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(
			"data: " + malformed + "\n\ndata: " + content + "\n\ndata: [DONE]\n\n",
		)),
	}, newHandlerPreHandler(&websearchCount))

	require.Nil(t, err)
	assert.NotContains(t, w.Body.String(), "bot_usage")
	assert.Contains(t, w.Body.String(), content)
}
