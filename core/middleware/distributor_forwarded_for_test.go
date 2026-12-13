//nolint:testpackage
package middleware

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

// requestMetaContext returns a context that went through the guard and holds
// what NewMetaByContext requires.
func requestMetaContext(t *testing.T, build func(*http.Request)) *gin.Context {
	t.Helper()

	c := guardedContext(t, build)
	c.Set(Group, model.GroupCache{})
	c.Set(Token, model.TokenCache{})
	c.Set(ModelConfig, model.ModelConfig{})

	return c
}

func TestNewMetaByContextCarriesArrivedForwardedList(t *testing.T) {
	config.GatewaySecret = "s3cret"
	t.Cleanup(func() { config.GatewaySecret = "" })

	c := requestMetaContext(t, func(req *http.Request) {
		req.Header.Set("X-Gateway-Secret", "s3cret")
		req.Header.Add("X-Forwarded-For", "6.6.6.6")
		req.Header.Add("X-Forwarded-For", "8.8.4.4")
	})

	// The guard has cut the header to the entry the gateway appended: the
	// consume log still gets the list the request arrived with.
	require.Equal(t, "8.8.4.4", c.Request.Header.Get("X-Forwarded-For"))
	require.Equal(t, "6.6.6.6, 8.8.4.4", NewMetaByContext(c, nil, mode.Responses).XForwardedFor)
}

func TestNewMetaByContextCarriesNoForwardedListTheRequestLacked(t *testing.T) {
	config.GatewaySecret = ""
	t.Cleanup(func() { config.GatewaySecret = "" })

	c := requestMetaContext(t, func(*http.Request) {})

	require.Empty(t, NewMetaByContext(c, nil, mode.Responses).XForwardedFor)
}
