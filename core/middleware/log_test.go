//nolint:testpackage
package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func accessLog(t *testing.T, prepare func(*gin.Context)) string {
	t.Helper()

	gin.SetMode(gin.TestMode)

	var out bytes.Buffer

	logger := logrus.New()
	logger.SetOutput(&out)
	logger.SetFormatter(&logrus.TextFormatter{
		DisableColors:    true,
		DisableTimestamp: true,
	})

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	prepare(c)

	NewLog(logger)(c)

	return out.String()
}

func TestNewLogReportsForwardedListTheRequestArrivedWith(t *testing.T) {
	config.GatewaySecret = "s3cret"
	t.Cleanup(func() { config.GatewaySecret = "" })

	// The line is written once the request is handled, by which time the
	// header holds the entry the gateway appended only.
	logged := accessLog(t, func(c *gin.Context) {
		c.Request.Header.Set("X-Gateway-Secret", "s3cret")
		c.Request.Header.Add("X-Forwarded-For", "6.6.6.6")
		c.Request.Header.Add("X-Forwarded-For", "8.8.4.4")
		GuardForwardedHeaders()(c)
	})

	require.Contains(t, logged, `x_forwarded_for="6.6.6.6, 8.8.4.4"`)
}

func TestNewLogReportsNoForwardedListTheRequestLacked(t *testing.T) {
	config.GatewaySecret = ""
	t.Cleanup(func() { config.GatewaySecret = "" })

	logged := accessLog(t, GuardForwardedHeaders())

	require.NotContains(t, logged, "x_forwarded_for")
}
