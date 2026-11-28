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

	handlers := map[string]func(
		*meta.Meta, *gin.Context, *http.Response,
	) (adaptor.DoResponseResult, adaptor.Error){
		"chat":   Handler,
		"rerank": RerankHandler,
	}

	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error_code":110,"error_msg":"Access token invalid or no longer valid"}`,
				)),
			}

			_, err := handler(&meta.Meta{OriginModel: "ernie"}, c, resp)
			if err == nil {
				t.Fatalf("expected error, got body %s", recorder.Body.String())
			}

			if err.StatusCode() != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", err.StatusCode())
			}
		})
	}
}
