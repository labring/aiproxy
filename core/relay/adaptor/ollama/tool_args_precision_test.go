package ollama_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/ollama"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolCallArgumentsKeepLargeIntegers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `{"model":"llama3","message":{"role":"assistant","tool_calls":[{"function":` +
		`{"name":"get","arguments":{"id":1234567890123456789}}}]},"done":true}`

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
		{"non-stream", body, ollama.Handler, `{\"id\":1234567890123456789}`},
		{"stream", body + "\n", ollama.StreamHandler, `{\"id\":1234567890123456789}`},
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
