//nolint:testpackage
package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A null entry of an add-channel request is an empty request. It is rejected
// with the validation error of an empty channel instead of crashing the binder.
func TestAddChannelHandlersRejectNullEntry(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for name, handler := range map[string]gin.HandlerFunc{
		"channels": AddChannels,
		"group":    AddGroupChannels,
		"global":   AddGlobalGroupChannels,
	} {
		t.Run(name, func(t *testing.T) {
			first := `{"type":1,"name":"a"}`
			if name == "global" {
				first = `{"type":1,"name":"a","group_id":"default"}`
			}

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Params = gin.Params{{Key: "group", Value: "default"}}
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/",
				strings.NewReader(`[`+first+`,null]`),
			)
			c.Request.Header.Set("Content-Type", "application/json")

			handler(c)

			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.Contains(t, recorder.Body.String(), "invalid channel type: 0")
		})
	}
}
