//nolint:testpackage
package baidu

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
)

// Wenxin reports errors as top-level error_code/error_msg with HTTP 200.
func TestHandlers_RootError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const errorMessage = `{"error_code":110,"error_msg":"Access token invalid or no longer valid"}`

	cases := map[string]struct {
		handle func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)
		body   string
		stream bool
	}{
		"chat":        {Handler, errorMessage, false},
		"rerank":      {RerankHandler, errorMessage, false},
		"chat stream": {StreamHandler, "data: " + errorMessage + "\n\n", true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			contentType := "application/json"
			if tc.stream {
				contentType = "text/event-stream"
			}

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {contentType}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}

			_, err := tc.handle(&meta.Meta{OriginModel: "ernie"}, c, resp)
			if err == nil {
				t.Fatalf("expected error, got body %s", recorder.Body.String())
			}

			if err.StatusCode() != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", err.StatusCode())
			}
		})
	}
}

func TestStreamHandlerStopsOnMidStreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	body := strings.Join([]string{
		`data: {"id":"as-1","result":"Hel","is_end":false}`,
		`data: {"error_code":336501,"error_msg":"rate limit"}`,
		`data: {"id":"as-1","result":"after","is_end":true}`,
		"",
	}, "\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	_, err := StreamHandler(&meta.Meta{OriginModel: "ernie"}, c, resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	out := recorder.Body.String()
	if count := strings.Count(out, `"chat.completion.chunk"`); count != 1 {
		t.Fatalf("chunks = %d, want 1", count)
	}

	if !strings.Contains(out, `data: {"error":{`) ||
		!strings.Contains(out, `"message":"rate limit"`) {
		t.Errorf("upstream error was not forwarded: %s", out)
	}

	if strings.Contains(out, "[DONE]") {
		t.Errorf("failed stream was terminated with [DONE]: %s", out)
	}

	if strings.Contains(out, "after") {
		t.Fatalf("content after the error was forwarded: %s", out)
	}
}
