package doc2x_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/doc2x"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestGetStatusTrimsBaseURLTrailingSlash(t *testing.T) {
	t.Parallel()

	var path string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":"success","data":{"status":"processing"}}`)
	}))
	defer server.Close()

	_, err := doc2x.GetStatus(
		t.Context(),
		meta.NewMeta(
			&model.Channel{BaseURL: server.URL + "/"},
			mode.ParsePdf,
			"doc2x-pdf",
			model.ModelConfig{},
		),
		"uid-1",
	)

	require.NoError(t, err)
	require.Equal(t, "/api/v2/parse/status", path)
}
