package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/middleware"
	"github.com/stretchr/testify/require"
)

func TestAdminAuthAllowsTheListedAddressesOnly(t *testing.T) {
	previousMode := gin.Mode()

	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })

	// The environment is read again at the end, once the settings are gone.
	t.Cleanup(config.ReloadEnv)

	t.Setenv("ADMIN_KEY", "the-admin-key")
	t.Setenv("ADMIN_API_ALLOWED_IPS", "127.0.0.1,203.0.113.0/24")
	config.ReloadEnv()

	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies([]string{"10.0.0.7"}))
	engine.Use(middleware.AdminAuth)
	engine.GET("/api/channel/:id", func(c *gin.Context) { c.String(http.StatusOK, "channel") })

	// call sends a request from an address, with the key in its header.
	call := func(address, key, forwardedFor string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"/api/channel/12",
			nil,
		)
		request.RemoteAddr = address + ":1234"
		request.Header.Set("Authorization", key)

		if forwardedFor != "" {
			request.Header.Set("X-Forwarded-For", forwardedFor)
		}

		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)

		return response
	}

	// A listed address gets in with the key.
	require.Equal(t, http.StatusOK, call("127.0.0.1", "the-admin-key", "").Code)
	require.Equal(t, http.StatusOK, call("203.0.113.9", "the-admin-key", "").Code)

	// Another address is refused before its key is looked at.
	refused := call("192.168.1.5", "the-admin-key", "")
	require.Equal(t, http.StatusForbidden, refused.Code)
	require.Contains(t, refused.Body.String(), "the admin API is not allowed from this address")

	// A listed address still needs the key.
	require.Equal(t, http.StatusUnauthorized, call("203.0.113.9", "another-key", "").Code)

	// The address is the client the trusted proxy names, not the proxy.
	require.Equal(t, http.StatusOK, call("10.0.0.7", "the-admin-key", "203.0.113.9").Code)
	require.Equal(t, http.StatusForbidden, call("10.0.0.7", "the-admin-key", "198.51.100.9").Code)

	// Without the setting, every address may.
	t.Setenv("ADMIN_API_ALLOWED_IPS", "")
	config.ReloadEnv()

	require.Equal(t, http.StatusOK, call("192.168.1.5", "the-admin-key", "").Code)
}
