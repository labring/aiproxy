//nolint:testpackage
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestIPBlockAnswersBlacklistedAddressesForbidden(t *testing.T) {
	oldBlacklist := config.GetIPBlacklist()
	t.Cleanup(func() { config.SetIPBlacklist(oldBlacklist) })

	gin.SetMode(gin.TestMode)

	config.SetIPBlacklist([]string{"203.0.113.7", "198.51.100.0/24"})

	for _, tc := range []struct {
		remote string
		want   int
	}{
		{remote: "203.0.113.7:1234", want: http.StatusForbidden},
		{remote: "198.51.100.9:1234", want: http.StatusForbidden},
		{remote: "203.0.113.8:1234", want: http.StatusOK},
		{remote: "198.51.101.1:1234", want: http.StatusOK},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models", nil)
		c.Request.RemoteAddr = tc.remote

		IPBlock(c)

		require.Equal(t, tc.want, recorder.Code, tc.remote)
	}
}
