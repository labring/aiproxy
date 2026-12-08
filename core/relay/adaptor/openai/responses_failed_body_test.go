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

func TestConvertResponsesNonStreamFailedBody(t *testing.T) {
	handlers := []struct {
		name    string
		mode    mode.Mode
		handler func(
			*meta.Meta,
			*gin.Context,
			*http.Response,
		) (adaptor.DoResponseResult, adaptor.Error)
	}{
		{"chat", mode.ChatCompletions, openai.ConvertResponsesToChatCompletionResponse},
		{"claude", mode.Anthropic, openai.ConvertResponsesToClaudeResponse},
		{"gemini", mode.Gemini, openai.ConvertResponsesToGeminiResponse},
	}
	bodies := []struct {
		name    string
		body    string
		status  int
		message string
	}{
		{
			"failed",
			`{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"boom"},"output":[]}`,
			http.StatusBadGateway,
			"boom",
		},
		{
			"rate limited",
			`{"id":"resp_1","status":"failed","error":{"code":"rate_limit_exceeded","message":"slow down"},"output":[]}`,
			http.StatusTooManyRequests,
			"slow down",
		},
		{
			"failed without error",
			`{"id":"resp_1","status":"failed","output":[]}`,
			http.StatusBadGateway,
			"upstream response failed",
		},
		{
			"error body",
			`{"error":{"message":"no capacity","type":"server_error"}}`,
			http.StatusBadGateway,
			"no capacity",
		},
	}

	for _, h := range handlers {
		for _, b := range bodies {
			t.Run(h.name+"/"+b.name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

				_, err := h.handler(
					&meta.Meta{Mode: h.mode, OriginModel: "m", ActualModel: "m"},
					c,
					&http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(b.body)),
					},
				)

				require.NotNil(t, err)
				assert.Equal(t, b.status, err.StatusCode())
				data, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.Contains(t, string(data), b.message)
				assert.Empty(t, w.Body.String())
			})
		}
	}
}
