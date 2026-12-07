package controller_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/controller"
	"github.com/stretchr/testify/require"
)

// A null content or part carries no tokens, so the estimate skips it instead of
// dereferencing it.
func TestGetGeminiRequestUsageSkipsNullElements(t *testing.T) {
	t.Parallel()

	const (
		system   = `"systemInstruction":{"parts":[{"text":"system"}]}`
		contents = `"contents":[{"role":"user","parts":[{"text":"hi"}]},` +
			`{"role":"model","parts":[{"text":"hello"}]}]`
	)

	for name, body := range map[string]string{
		"system instruction part": `{"systemInstruction":{"parts":[{"text":"system"},null]},` +
			contents + `}`,
		"content": `{` + system + `,"contents":[null,{"role":"user","parts":[{"text":"hi"}]},` +
			`{"role":"model","parts":[{"text":"hello"}]}]}`,
		"part": `{` + system + `,"contents":[{"role":"user","parts":[{"text":"hi"}]},` +
			`{"role":"model","parts":[null,{"text":"hello"}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			want := estimateGeminiRequestUsage(t, `{`+system+`,`+contents+`}`).Usage

			require.Equal(t, want, estimateGeminiRequestUsage(t, body).Usage)
		})
	}
}

func estimateGeminiRequestUsage(t *testing.T, body string) controller.RequestUsage {
	t.Helper()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/gemini-2.5-pro:generateContent",
		strings.NewReader(body),
	)
	c.Request.Header.Set("Content-Type", "application/json")

	usage, err := controller.GetGeminiRequestUsage(c, model.ModelConfig{Model: "gemini-2.5-pro"})
	require.NoError(t, err)

	return usage
}
