//nolint:testpackage
package openai

import (
	"errors"
	"reflect"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jsonValue decodes a JSON document for value comparison, ignoring formatting.
func jsonValue(t *testing.T, data []byte) any {
	t.Helper()

	var value any
	require.NoError(t, sonic.Unmarshal(data, &value))

	return value
}

// assertPreHandlerModified runs a pre handler on body and checks that the
// reported flag says exactly whether the node's content changed.
func assertPreHandlerModified(t *testing.T, handler PreHandler, body string) bool {
	t.Helper()

	node, err := common.GetJSONNodeNoCopy([]byte(body))
	require.NoError(t, err)

	before := jsonValue(t, []byte(body))

	modified, err := handler(&meta.Meta{}, &node)
	require.NoError(t, err)

	after, err := node.MarshalJSON()
	require.NoError(t, err)

	assert.Equal(t,
		!reflect.DeepEqual(before, jsonValue(t, after)),
		modified,
		"the modified flag must say whether the content changed")

	return modified
}

func TestStreamReasoningToReasoningContentPreHandlerReportsModified(t *testing.T) {
	t.Parallel()

	handler := StreamReasoningToReasoningContentPreHandler

	for name, tt := range map[string]struct {
		body     string
		modified bool
	}{
		"reasoning delta": {
			body:     `{"choices":[{"index":0,"delta":{"reasoning":"think"}}]}`,
			modified: true,
		},
		"content delta": {
			body: `{"choices":[{"index":0,"delta":{"content":"answer"}}]}`,
		},
		"empty choices": {
			body: `{"choices":[],"usage":{"total_tokens":1}}`,
		},
		"one of two choices": {
			body:     `{"choices":[{"index":0,"delta":{"content":"a"}},{"index":1,"delta":{"reasoning":"b"}}]}`,
			modified: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			modified := assertPreHandlerModified(t, handler, tt.body)
			assert.Equal(t, tt.modified, modified)
		})
	}
}

func TestReasoningToReasoningContentPreHandlerReportsModified(t *testing.T) {
	t.Parallel()

	handler := ReasoningToReasoningContentPreHandler

	for name, tt := range map[string]struct {
		body     string
		modified bool
	}{
		"message reasoning": {
			body:     `{"choices":[{"index":0,"message":{"role":"assistant","reasoning":"think","content":"answer"}}]}`,
			modified: true,
		},
		"message without reasoning": {
			body: `{"choices":[{"index":0,"message":{"role":"assistant","content":"answer"}}]}`,
		},
		"empty choices": {
			body: `{"choices":[],"usage":{"total_tokens":1}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			modified := assertPreHandlerModified(t, handler, tt.body)
			assert.Equal(t, tt.modified, modified)
		})
	}
}

func TestReasoningPreHandlersRewriteTheField(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		handler PreHandler
		body    string
	}{
		"stream": {
			handler: StreamReasoningToReasoningContentPreHandler,
			body:    `{"choices":[{"index":0,"delta":{"reasoning":"think","content":"answer"}}]}`,
		},
		"non-stream": {
			handler: ReasoningToReasoningContentPreHandler,
			body:    `{"choices":[{"index":0,"message":{"reasoning":"think","content":"answer"}}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			node, err := common.GetJSONNodeNoCopy([]byte(tt.body))
			require.NoError(t, err)

			modified, err := tt.handler(&meta.Meta{}, &node)
			require.NoError(t, err)
			assert.True(t, modified)

			after, err := node.MarshalJSON()
			require.NoError(t, err)

			var rewritten struct {
				Choices []struct {
					Delta   map[string]any `json:"delta"`
					Message map[string]any `json:"message"`
				} `json:"choices"`
			}
			require.NoError(t, sonic.Unmarshal(after, &rewritten))

			message := rewritten.Choices[0].Message
			if message == nil {
				message = rewritten.Choices[0].Delta
			}

			assert.Equal(t, "think", message["reasoning_content"])
			assert.NotContains(t, message, "reasoning")
		})
	}
}

func TestChainPreHandlersReportsModified(t *testing.T) {
	t.Parallel()

	noop := PreHandler(func(_ *meta.Meta, _ *ast.Node) (bool, error) {
		return false, nil
	})

	failing := PreHandler(func(_ *meta.Meta, _ *ast.Node) (bool, error) {
		return false, errors.New("boom")
	})

	untouched := `{"choices":[{"index":0,"message":{"content":"answer"}}]}`
	rewritten := `{"choices":[{"index":0,"message":{"reasoning":"think","content":"answer"}}]}`

	for name, tt := range map[string]struct {
		handler  PreHandler
		body     string
		modified bool
	}{
		"no handler changes the node": {
			handler: chainPreHandlers(noop, ReasoningToReasoningContentPreHandler),
			body:    untouched,
		},
		"a handler changes the node": {
			handler:  chainPreHandlers(ReasoningToReasoningContentPreHandler, noop),
			body:     rewritten,
			modified: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			modified := assertPreHandlerModified(t, tt.handler, tt.body)
			assert.Equal(t, tt.modified, modified)
		})
	}

	assert.Nil(t, chainPreHandlers(nil, nil))

	// an error keeps what the handlers before it reported
	for name, tt := range map[string]struct {
		handler  PreHandler
		body     string
		modified bool
	}{
		"after a change": {
			handler:  chainPreHandlers(ReasoningToReasoningContentPreHandler, failing),
			body:     rewritten,
			modified: true,
		},
		"before any change": {
			handler: chainPreHandlers(noop, failing),
			body:    untouched,
		},
	} {
		t.Run("error "+name, func(t *testing.T) {
			t.Parallel()

			node, err := common.GetJSONNodeNoCopy([]byte(tt.body))
			require.NoError(t, err)

			modified, err := tt.handler(&meta.Meta{}, &node)
			require.EqualError(t, err, "boom")
			assert.Equal(t, tt.modified, modified)
		})
	}
}
