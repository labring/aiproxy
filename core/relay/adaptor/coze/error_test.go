//nolint:testpackage
package coze

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

func TestErrorHandlerParsesCozeError(t *testing.T) {
	t.Parallel()

	resp := &http.Response{
		StatusCode: http.StatusBadRequest,
		Body: io.NopCloser(strings.NewReader(
			`{"code":4001,"msg":"invalid bot id"}`,
		)),
	}

	err := ErrorHandler(resp)
	if err.StatusCode() != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, err.StatusCode())
	}

	body, marshalErr := err.MarshalJSON()
	if marshalErr != nil {
		t.Fatalf("marshal error: %v", marshalErr)
	}

	if !strings.Contains(string(body), `"message":"invalid bot id"`) {
		t.Fatalf("expected coze message, got %s", body)
	}

	if !strings.Contains(string(body), `"code":4001`) {
		t.Fatalf("expected coze code, got %s", body)
	}

	if !strings.Contains(string(body), `"type":"`+relaymodel.ErrorTypeUpstream+`"`) {
		t.Fatalf("expected upstream type, got %s", body)
	}
}

func TestHandlerNonZeroCodeReturnsBadGateway(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(
			`{"code":4001,"msg":"upstream failure"}`,
		)),
	}

	_, err := Handler(&meta.Meta{}, c, resp)
	if err == nil {
		t.Fatal("expected error for non-zero coze code, got nil")
	}

	if err.StatusCode() != http.StatusBadGateway {
		t.Fatalf("expected status %d, got %d", http.StatusBadGateway, err.StatusCode())
	}

	body, marshalErr := err.MarshalJSON()
	if marshalErr != nil {
		t.Fatalf("marshal error: %v", marshalErr)
	}

	if !strings.Contains(string(body), `"message":"upstream failure"`) {
		t.Fatalf("expected error message, got %s", body)
	}
}
