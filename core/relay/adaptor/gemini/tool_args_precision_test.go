package gemini_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponseToolCallArgumentsKeepLargeIntegers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":` +
		`{"name":"get","args":{"id":1234567890123456789}}}]},"finishReason":"STOP"}]}`
	stream := "data: " + body + "\n\n"

	type handlerFunc func(
		*meta.Meta,
		*gin.Context,
		*http.Response,
	) (adaptor.DoResponseResult, adaptor.Error)

	cases := []struct {
		name    string
		body    string
		handler handlerFunc
		want    string
	}{
		{"openai", body, gemini.Handler, `{\"id\":1234567890123456789}`},
		{"openai stream", stream, gemini.StreamHandler, `{\"id\":1234567890123456789}`},
		{"claude", body, gemini.ClaudeHandler, `{"id":1234567890123456789}`},
		{"claude stream", stream, gemini.ClaudeStreamHandler, `{\"id\":1234567890123456789}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			_, err := tc.handler(&meta.Meta{}, c, &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Nil(t, err)
			assert.Contains(t, w.Body.String(), tc.want)
		})
	}
}
