//nolint:testpackage
package baidu

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A null image carries nothing to convert, so it is skipped instead of being
// dereferenced.
func TestImageHandlerSkipsNullData(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	_, err := ImageHandler(&meta.Meta{}, c, &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(
			strings.NewReader(`{"id":"1","data":[null,{"b64_image":"aGk="}]}`),
		),
	})
	require.Nil(t, err)
	assert.JSONEq(
		t,
		`{"created":0,"data":[{"b64_json":"aGk="}],"usage":null}`,
		w.Body.String(),
	)
}
