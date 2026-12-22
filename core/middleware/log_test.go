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

	require.Contains(t, logged, `xff="6.6.6.6, 8.8.4.4"`)
}

func TestNewLogReportsNoForwardedListTheRequestLacked(t *testing.T) {
	config.GatewaySecret = ""
	t.Cleanup(func() { config.GatewaySecret = "" })

	logged := accessLog(t, GuardForwardedHeaders())

	require.NotContains(t, logged, "xff=")
}

func TestNewLogHidesTheKeyOfTheQuery(t *testing.T) {
	// A browser cannot set a header on an event stream, so the console sends
	// the admin key of the test routes in the query.
	logged := accessLog(t, func(c *gin.Context) {
		c.Request.URL.RawQuery = "key=the-admin-key&config[key1]=value1&model=m"
	})

	require.NotContains(t, logged, "the-admin-key")
	require.Contains(t, logged, `/?key=<set>&config[key1]=value1&model=m`)
}

func TestHideKey(t *testing.T) {
	for _, tc := range []struct {
		name, query, want string
	}{
		{"first", "key=abc&model=m", "key=<set>&model=m"},
		{"middle", "model=m&key=abc&page=2", "model=m&key=<set>&page=2"},
		{"last", "model=m&key=abc", "model=m&key=<set>"},
		{"empty", "key=", "key=<set>"},
		{"repeated", "key=abc&key=def", "key=<set>&key=<set>"},
		{
			// A parameter that merely holds the word names something else.
			"a name that holds the word",
			"monkey=1&token_id=3&config[key1]=value1&key_name=k",
			"monkey=1&token_id=3&config[key1]=value1&key_name=k",
		},
		{"no query", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, hideKey(tc.query))
		})
	}
}
