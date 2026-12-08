package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/require"
)

func TestHandlerRejectsErrorBodyWithStatusOK(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		body string
	}{
		{"nested error", `{"error":{"message":"quota exceeded","type":"insufficient_quota"}}`},
		{"flat code and message", `{"code":10007,"message":"user flow limit","sid":"x"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)
			result, relayErr := openai.Handler(&meta.Meta{ActualModel: "spark"}, c, &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}, nil)
			require.NotNil(t, relayErr)
			require.Equal(t, http.StatusBadGateway, relayErr.StatusCode())
			require.Zero(t, result.Usage.TotalTokens)
			require.Empty(t, recorder.Body.String())
		})
	}
}

func TestHandlerKeepsValidResponseWithCodeField(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)
	body := `{"code":0,"message":"success","choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}]}`
	_, relayErr := openai.Handler(&meta.Meta{ActualModel: "spark"}, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil)
	require.Nil(t, relayErr)
	require.Equal(t, http.StatusOK, recorder.Code)
}

func TestClaudeHandlerRejectsErrorBodyWithStatusOK(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		body string
	}{
		{"nested error", `{"error":{"message":"quota exceeded","type":"insufficient_quota"}}`},
		{"flat code and message", `{"code":10007,"message":"user flow limit","sid":"x"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/messages",
				nil,
			)
			result, relayErr := openai.ClaudeHandler(
				&meta.Meta{OriginModel: "claude-3-5-sonnet", ActualModel: "spark"},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tt.body)),
				},
			)
			require.NotNil(t, relayErr)
			require.Equal(t, http.StatusBadGateway, relayErr.StatusCode())
			require.Zero(t, result.Usage.TotalTokens)
			require.Empty(t, recorder.Body.String())
		})
	}
}

func TestClaudeHandlerKeepsValidResponseWithCodeField(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)
	body := `{"code":0,"message":"success","choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}]}`
	_, relayErr := openai.ClaudeHandler(
		&meta.Meta{OriginModel: "claude-3-5-sonnet", ActualModel: "spark"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Nil(t, relayErr)
	require.Equal(t, http.StatusOK, recorder.Code)
}

func TestGeminiHandlerRejectsErrorBodyWithStatusOK(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		body string
	}{
		{"nested error", `{"error":{"message":"quota exceeded","type":"insufficient_quota"}}`},
		{"flat code and message", `{"code":10007,"message":"user flow limit","sid":"x"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/gemini-2.5-flash:generateContent",
				nil,
			)
			result, relayErr := openai.GeminiHandler(
				&meta.Meta{OriginModel: "gemini-2.5-flash", ActualModel: "spark"},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tt.body)),
				},
			)
			require.NotNil(t, relayErr)
			require.Equal(t, http.StatusBadGateway, relayErr.StatusCode())
			require.Zero(t, result.Usage.TotalTokens)
			require.Empty(t, recorder.Body.String())
		})
	}
}

func TestGeminiHandlerKeepsValidResponseWithCodeField(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/gemini-2.5-flash:generateContent",
		nil,
	)
	body := `{"code":0,"message":"success","choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}]}`
	_, relayErr := openai.GeminiHandler(
		&meta.Meta{OriginModel: "gemini-2.5-flash", ActualModel: "spark"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	)
	require.Nil(t, relayErr)
	require.Equal(t, http.StatusOK, recorder.Code)
}
