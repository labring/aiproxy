//nolint:testpackage
package ali

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
)

func TestImageHandlerFailedTaskReturnsBadGateway(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks/task-123" {
			t.Errorf("unexpected task path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(
			[]byte(
				`{"output":{"task_id":"task-123","task_status":"FAILED","message":"image generation failed"}}`,
			),
		)
	}))
	defer server.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	channel := &coremodel.Channel{
		BaseURL: server.URL,
		Key:     "test-key",
	}
	m := meta.NewMeta(channel, mode.ImagesGenerations, "wanx-v1", coremodel.ModelConfig{})
	m.Set(MetaResponseFormat, "url")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(
			`{"output":{"task_id":"task-123","task_status":"PENDING"}}`,
		)),
	}

	_, err := ImageHandler(m, c, resp)
	if err == nil {
		t.Fatal("expected error for failed ali image task, got nil")
	}

	if err.StatusCode() != http.StatusBadGateway {
		t.Fatalf("expected status %d, got %d", http.StatusBadGateway, err.StatusCode())
	}

	body, marshalErr := err.MarshalJSON()
	if marshalErr != nil {
		t.Fatalf("marshal error: %v", marshalErr)
	}

	if !strings.Contains(string(body), `"message":"image generation failed"`) {
		t.Fatalf("expected error message, got %s", body)
	}
}
