package ollama_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A null tool call carries nothing to convert, so it is skipped instead of
// being dereferenced.
func TestHandlersSkipNullToolCall(t *testing.T) {
	t.Parallel()

	const body = `{"model":"llama3","message":{"role":"assistant","content":"hi",` +
		`"tool_calls":[null]},"done":true}`

	for name, stream := range map[string]bool{"stream": true, "non-stream": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w, err := runOllamaHandler(t, stream, body+"\n")
			require.NoError(t, err)
			assert.Contains(t, w.Body.String(), `"content":"hi"`)
		})
	}
}
