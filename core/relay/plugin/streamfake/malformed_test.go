//nolint:testpackage
package streamfake

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStreamDoResponseStub struct{ chunks string }

func (s fakeStreamDoResponseStub) DoResponse(
	_ *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	_ *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	_, _ = c.Writer.WriteString(s.chunks)

	return adaptor.DoResponseResult{}, nil
}

// A chunk is edited at the end of the stream, so one that is not valid JSON
// carries nothing to convert.
func TestStreamFakeIgnoresMalformedLastChunk(t *testing.T) {
	rw := &fakeStreamResponseWriter{}

	err := rw.parseStreamingData(
		[]byte(
			"data: {\"id\":\"chatcmpl-1\",\"model\":\"gpt-4.1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}],\"usage\":{\"total_tokens\":1}," + "\x01" + ":1}\n\n",
		),
	)
	require.NoError(t, err)
	assert.Nil(t, rw.lastChunk)

	_, err = rw.convertToNonStream()
	require.Error(t, err)
}

// Nothing has reached the client when the collected chunks cannot be
// converted, so the failure is reported instead of replying with an empty
// body.
func TestHandleFakeStreamResponseReportsUnconvertibleStream(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	do := fakeStreamDoResponseStub{chunks: "data: {\"choices\":[],\x01:1}\n\n"}
	_, err := (&StreamFake{}).handleFakeStreamResponse(
		newStreamFakeTestMeta(),
		nil,
		c,
		&http.Response{},
		do,
	)

	require.NotNil(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())
	assert.Empty(t, w.Body.String())
}
