package router_test

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/middleware"
	aiproxyrouter "github.com/labring/aiproxy/core/router"
	"github.com/stretchr/testify/require"
)

// logsWithDetail are the lists of the logs that answer with the detail of the
// requests, which carries their content, when they are asked for it. Only then
// are they audited: a list of the logs alone is asked for again and again by
// the console.
var logsWithDetail = []string{
	"GET /api/log/:group",
	"GET /api/log/:group/group_channel",
	"GET /api/log/:group/group_channel/search",
	"GET /api/log/:group/search",
	"GET /api/logs/",
	"GET /api/logs/consume_error",
	"GET /api/logs/group_channel",
	"GET /api/logs/group_channel/search",
	"GET /api/logs/search",
}

// auditedAdminRoutes is the audit of the admin API: every route it audits,
// with the resource and the action the call is recorded as. A route of the
// admin API that is not listed here leaves no record.
var auditedAdminRoutes = map[string]string{
	"POST /api/channel/":                 "channel:create",
	"GET /api/channel/:id":               "channel:read",
	"PUT /api/channel/:id":               "channel:update",
	"DELETE /api/channel/:id":            "channel:delete",
	"POST /api/channel/:id/status":       "channel:set_status",
	"GET /api/channel/:id/test":          "channel:test",
	"GET /api/channel/:id/test/*model":   "channel:test",
	"POST /api/channel/test-preview":     "channel:test",
	"POST /api/channel/test-preview-all": "channel:test",
	"POST /api/channels/":                "channel:create_batch",
	"GET /api/channels/":                 "channel:list",
	"GET /api/channels/all":              "channel:list",
	"POST /api/channels/batch_delete":    "channel:delete_batch",
	"POST /api/channels/import/oneapi":   "channel:import",
	"GET /api/channels/search":           "channel:search",
	"GET /api/channels/test":             "channel:test",

	"POST /api/group/:group/channel/":                 "group_channel:create",
	"GET /api/group/:group/channel/:id":               "group_channel:read",
	"PUT /api/group/:group/channel/:id":               "group_channel:update",
	"DELETE /api/group/:group/channel/:id":            "group_channel:delete",
	"POST /api/group/:group/channel/:id/status":       "group_channel:set_status",
	"GET /api/group/:group/channel/:id/test":          "group_channel:test",
	"GET /api/group/:group/channel/:id/test/*model":   "group_channel:test",
	"GET /api/group/:group/channel/:id/tests":         "group_channel:test",
	"POST /api/group/:group/channel/test-preview":     "group_channel:test",
	"POST /api/group/:group/channel/test-preview-all": "group_channel:test",
	"POST /api/group/:group/channels/":                "group_channel:create_batch",
	"GET /api/group/:group/channels/":                 "group_channel:list",
	"POST /api/group/:group/channels/batch_delete":    "group_channel:delete_batch",
	"POST /api/group/:group/channels/import/oneapi":   "group_channel:import",
	"GET /api/group/:group/channels/search":           "group_channel:search",
	"POST /api/group_channel/":                        "group_channel:create",
	"GET /api/group_channel/:id":                      "group_channel:read",
	"PUT /api/group_channel/:id":                      "group_channel:update",
	"DELETE /api/group_channel/:id":                   "group_channel:delete",
	"POST /api/group_channel/:id/status":              "group_channel:set_status",
	"GET /api/group_channel/:id/test":                 "group_channel:test",
	"GET /api/group_channel/:id/test/*model":          "group_channel:test",
	"GET /api/group_channel/:id/tests":                "group_channel:test",
	"POST /api/group_channel/test-preview":            "group_channel:test",
	"POST /api/group_channel/test-preview-all":        "group_channel:test",
	"POST /api/group_channels/":                       "group_channel:create_batch",
	"GET /api/group_channels/":                        "group_channel:list",
	"POST /api/group_channels/batch_delete":           "group_channel:delete_batch",
	"POST /api/group_channels/import/oneapi":          "group_channel:import",
	"GET /api/group_channels/search":                  "group_channel:search",

	"POST /api/token/:group":              "token:create",
	"GET /api/token/:group":               "token:list",
	"GET /api/token/:group/:id":           "token:read",
	"PUT /api/token/:group/:id":           "token:update",
	"DELETE /api/token/:group/:id":        "token:delete",
	"POST /api/token/:group/:id/name":     "token:rename",
	"POST /api/token/:group/:id/rotate":   "token:rotate",
	"POST /api/token/:group/:id/status":   "token:set_status",
	"POST /api/token/:group/batch_delete": "token:delete_batch",
	"GET /api/token/:group/search":        "token:search",
	"GET /api/tokens/":                    "token:list",
	"GET /api/tokens/:id":                 "token:read",
	"PUT /api/tokens/:id":                 "token:update",
	"DELETE /api/tokens/:id":              "token:delete",
	"POST /api/tokens/:id/name":           "token:rename",
	"POST /api/tokens/:id/rotate":         "token:rotate",
	"POST /api/tokens/:id/status":         "token:set_status",
	"POST /api/tokens/batch_delete":       "token:delete_batch",
	"GET /api/tokens/search":              "token:search",

	"POST /api/group/:group":           "group:create",
	"PUT /api/group/:group":            "group:update",
	"DELETE /api/group/:group":         "group:delete",
	"POST /api/group/:group/rpm_ratio": "group:update",
	"POST /api/group/:group/status":    "group:set_status",
	"POST /api/group/:group/tpm_ratio": "group:update",
	"POST /api/groups/batch_delete":    "group:delete_batch",
	"POST /api/groups/batch_status":    "group:set_status",

	"POST /api/group/:group/model_config/*model":              "model_config:save",
	"PUT /api/group/:group/model_config/*model":               "model_config:update",
	"DELETE /api/group/:group/model_config/*model":            "model_config:delete",
	"POST /api/group/:group/model_configs/":                   "model_config:save",
	"PUT /api/group/:group/model_configs/":                    "model_config:update",
	"DELETE /api/group/:group/model_configs/":                 "model_config:delete_batch",
	"POST /api/group/:group/scope_model_config/*model":        "model_config:save",
	"DELETE /api/group/:group/scope_model_config/*model":      "model_config:delete",
	"POST /api/group/:group/scope_model_configs/":             "model_config:save",
	"POST /api/group/:group/scope_model_configs/batch_delete": "model_config:delete_batch",
	"POST /api/model_config/*model":                           "model_config:save",
	"DELETE /api/model_config/*model":                         "model_config:delete",
	"POST /api/model_configs/":                                "model_config:save",
	"POST /api/model_configs/batch_delete":                    "model_config:delete_batch",

	"POST /api/option/":      "option:update",
	"PUT /api/option/":       "option:update",
	"PUT /api/option/:key":   "option:update",
	"POST /api/option/batch": "option:update",

	"POST /api/embedmcp/":                          "mcp:save",
	"GET /api/embedmcp/":                           "mcp:list",
	"GET /api/group/:group/mcp/":                   "mcp:list",
	"GET /api/group/:group/mcp/:id":                "mcp:read",
	"POST /api/mcp/group/:group":                   "mcp:create",
	"GET /api/mcp/group/:group":                    "mcp:list",
	"GET /api/mcp/group/:group/:id":                "mcp:read",
	"PUT /api/mcp/group/:group/:id":                "mcp:update",
	"DELETE /api/mcp/group/:group/:id":             "mcp:delete",
	"POST /api/mcp/group/:group/:id/status":        "mcp:set_status",
	"GET /api/mcp/group/all":                       "mcp:list",
	"POST /api/mcp/public/":                        "mcp:create",
	"POST /api/mcp/public/:id":                     "mcp:update",
	"GET /api/mcp/public/:id":                      "mcp:read",
	"PUT /api/mcp/public/:id":                      "mcp:save",
	"DELETE /api/mcp/public/:id":                   "mcp:delete",
	"POST /api/mcp/public/:id/group/:group/params": "mcp:save",
	"GET /api/mcp/public/:id/group/:group/params":  "mcp:read",
	"POST /api/mcp/public/:id/status":              "mcp:set_status",
	"POST /api/mcp/publics/":                       "mcp:save",
	"GET /api/mcp/publics/":                        "mcp:list",
	"GET /api/mcp/publics/all":                     "mcp:list",
	"POST /api/test-embedmcp/:id":                  "mcp:test",
	"GET /api/test-embedmcp/:id":                   "mcp:test",
	"DELETE /api/test-embedmcp/:id":                "mcp:test",
	"GET /api/test-embedmcp/:id/sse":               "mcp:test",
	"GET /api/test-publicmcp/:group/:id/sse":       "mcp:test",

	"GET /api/log/:group/detail/:log_id":               "log:detail",
	"GET /api/log/:group/export":                       "log:export",
	"DELETE /api/log/:group/group_channel":             "log:delete",
	"GET /api/log/:group/group_channel/detail/:log_id": "log:detail",
	"GET /api/log/:group/group_channel/export":         "log:export",
	"DELETE /api/logs/":                                "log:delete",
	"GET /api/logs/detail/:log_id":                     "log:detail",
	"GET /api/logs/export":                             "log:export",
	"DELETE /api/logs/group_channel":                   "log:delete",
	"GET /api/logs/group_channel/detail/:log_id":       "log:detail",
	"GET /api/logs/group_channel/export":               "log:export",

	"DELETE /api/monitor/":           "monitor:clear",
	"DELETE /api/monitor/:id":        "monitor:clear",
	"DELETE /api/monitor/:id/*model": "monitor:clear",
}

func TestAdminAPIAuditRoutes(t *testing.T) {
	previousMode := gin.Mode()

	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })

	engine := gin.New()
	aiproxyrouter.SetAPIRouter(engine)

	audited := make([]string, 0, len(auditedAdminRoutes))

	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") || route.Path == "/api/status" {
			continue
		}

		key := route.Method + " " + route.Path

		action, resource, ok := middleware.AuditRoute(route.Method, route.Path, nil)

		recorded := ""
		if ok {
			recorded = resource + ":" + action

			audited = append(audited, key)
		}

		require.Equal(t, auditedAdminRoutes[key], recorded, key)
	}

	// Every route of the table is still one of the admin API.
	require.ElementsMatch(t, audited, slices.Collect(maps.Keys(auditedAdminRoutes)))

	// Asking the lists for the detail of the requests adds the lists of the
	// logs, and nothing else.
	withDetail := make([]string, 0, len(audited)+len(logsWithDetail))

	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") || route.Path == "/api/status" {
			continue
		}

		query := url.Values{"include_detail": {"true"}}

		if _, _, ok := middleware.AuditRoute(route.Method, route.Path, query); ok {
			withDetail = append(withDetail, route.Method+" "+route.Path)
		}
	}

	require.ElementsMatch(t, withDetail, append(audited, logsWithDetail...))
}
