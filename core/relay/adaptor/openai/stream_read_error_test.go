package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingStreamReader struct {
	prefix *strings.Reader
	err    error
}

func (r *failingStreamReader) Read(p []byte) (int, error) {
	if r.prefix != nil && r.prefix.Len() > 0 {
		n, err := r.prefix.Read(p)
		if err == io.EOF {
			return n, nil
		}

		return n, err
	}

	return 0, r.err
}

func runStreamWithReadError(
	t *testing.T,
	m mode.Mode,
	path string,
	prefix string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body: io.NopCloser(&failingStreamReader{
			prefix: strings.NewReader(prefix),
			err:    io.ErrUnexpectedEOF,
		}),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	mt := &meta.Meta{Mode: m, OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	var err adaptor.Error
	switch m {
	case mode.ChatCompletions:
		_, err = openai.StreamHandler(mt, c, resp, nil)
	case mode.Anthropic:
		_, err = openai.ClaudeStreamHandler(mt, c, resp)
	case mode.Gemini:
		_, err = openai.GeminiStreamHandler(mt, c, resp)
	default:
		t.Fatalf("unexpected mode: %v", m)
	}

	return w, err
}

func TestStreamHandlersReturnReadErrorBeforeOutput(t *testing.T) {
	cases := []struct {
		name string
		mode mode.Mode
		path string
	}{
		{"openai", mode.ChatCompletions, "/v1/chat/completions"},
		{"claude", mode.Anthropic, "/v1/messages"},
		{"gemini", mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := runStreamWithReadError(t, tc.mode, tc.path, "")
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())
			assert.Contains(t, string(must(err.MarshalJSON())), io.ErrUnexpectedEOF.Error())
			assert.Empty(t, w.Body.String())
		})
	}
}

func TestStreamHandlersForwardReadErrorAfterOutput(t *testing.T) {
	prefix := streamPartialChunk + "\n\n"

	t.Run("openai", func(t *testing.T) {
		w, err := runStreamWithReadError(t, mode.ChatCompletions, "/v1/chat/completions", prefix)
		require.Nil(t, err)

		out := w.Body.String()
		assert.Contains(t, out, "partial")
		assert.Contains(t, out, io.ErrUnexpectedEOF.Error())
		assert.NotContains(t, out, "[DONE]")
	})

	t.Run("claude", func(t *testing.T) {
		w, err := runStreamWithReadError(t, mode.Anthropic, "/v1/messages", prefix)
		require.Nil(t, err)

		out := w.Body.String()
		assert.Contains(t, out, "partial")
		assert.Contains(t, out, "event: error")
		assert.Contains(t, out, io.ErrUnexpectedEOF.Error())
		assert.NotContains(t, out, "message_stop")
		assert.NotContains(t, out, "end_turn")
	})

	t.Run("gemini", func(t *testing.T) {
		w, err := runStreamWithReadError(
			t, mode.Gemini, "/v1beta/models/gpt-4o:streamGenerateContent", prefix,
		)
		require.Nil(t, err)

		out := w.Body.String()
		assert.Contains(t, out, "partial")
		assert.Contains(t, out, io.ErrUnexpectedEOF.Error())
	})
}
