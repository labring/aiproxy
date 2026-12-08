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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolCallArgumentsKeepLargeIntegers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	chat := `{"id":"c1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,` +
		`"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function",` +
		`"function":{"name":"get","arguments":"{\"id\":1234567890123456789}"}}]},` +
		`"finish_reason":"tool_calls"}]}`
	responses := `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5",` +
		`"output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1",` +
		`"name":"get","arguments":"{\"id\":1234567890123456789}"}]}`

	type handlerFunc func(
		*meta.Meta,
		*gin.Context,
		*http.Response,
	) (adaptor.DoResponseResult, adaptor.Error)

	cases := []struct {
		name    string
		body    string
		handler handlerFunc
	}{
		{"chat to claude", chat, openai.ClaudeHandler},
		{"chat to gemini", chat, openai.GeminiHandler},
		{"responses to claude", responses, openai.ConvertResponsesToClaudeResponse},
		{"responses to gemini", responses, openai.ConvertResponsesToGeminiResponse},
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
			assert.Contains(t, w.Body.String(), `{"id":1234567890123456789}`)
		})
	}
}
