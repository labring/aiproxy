//nolint:bodyclose // synthetic in-memory responses; the handlers under test close the body
package voyage_test

import (
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/voyage"
	"github.com/labring/aiproxy/core/relay/mode"
)

// A response whose syntax error lies behind the fields read first used to
// crash the handlers that edit it: the body is read lazily, so the error only
// surfaced when the response was edited.
func TestHandlersRejectMalformedResponse(t *testing.T) {
	t.Parallel()

	const junk = ",\x01:1}"

	for name, run := range map[string]func() adaptor.Error{
		"embeddings": func() adaptor.Error {
			c, _ := newGinContext()
			_, err := voyage.EmbeddingsHandler(newMeta(mode.Embeddings, "voyage-4"), c,
				newResponse(http.StatusOK, `{"data":[{"embedding":[0.1],"index":0}],"usage":{"total_tokens":7}`+junk))

			return err
		},
		"multimodal": func() adaptor.Error {
			c, _ := newGinContext()
			_, err := voyage.MultimodalEmbeddingsHandler(newMeta(mode.Embeddings, "voyage-multimodal-3"), c,
				newResponse(http.StatusOK, `{"data":[{"embedding":[0.1],"index":0}],"usage":{"total_tokens":7}`+junk))

			return err
		},
		"contextualized": func() adaptor.Error {
			c, _ := newGinContext()
			_, err := voyage.ContextualizedEmbeddingsHandler(
				newContextualMeta(t, "voyage-context-4", 1),
				c,
				newResponse(http.StatusOK, `{"data":[{"object":"list","index":0,"data":[{"object":"embedding","embedding":[0.1],"index":0,"text":"alpha"}]}],"usage":{"total_tokens":7}`+junk),
			)

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := run()
			if err == nil || err.StatusCode() != http.StatusInternalServerError {
				t.Fatalf("a malformed response must fail with 500, got %v", err)
			}
		})
	}
}
