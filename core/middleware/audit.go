package middleware

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/audit"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/common/trylock"
	"github.com/labring/aiproxy/core/model"
)

const (
	auditMaxQueryLength      = 512
	auditMaxPathLength       = 512
	auditMaxUserAgentLength  = 256
	auditMaxResourceIDLength = 128

	// auditMaxBodyLength is the longest request body that is read as a whole
	// to be kept. A longer one leaves a marker instead, and its handler reads
	// the rest of it on its own.
	auditMaxBodyLength = 256 * 1024

	// auditMaxDetailLength is the longest body an audit log keeps. A longer
	// one is cut, and the record says so.
	auditMaxDetailLength = 16 * 1024

	// auditAuthFailureWindow is the time over which the rejected requests of
	// one address are counted.
	auditAuthFailureWindow = 10 * time.Minute

	// auditAuthFailureAlertAt is the number of rejected requests of one
	// address within the window that raises an alert.
	auditAuthFailureAlertAt = 5

	// auditAuthFailureAlertGap is the least time between two alerts, whatever
	// the addresses: a flood of attempts does not become a flood of alerts.
	auditAuthFailureAlertGap = time.Minute

	// auditAuthFailureRowsPerMinute is the most records the rejected requests
	// of one address leave per minute. Anyone can send those, so they cannot
	// be kept one by one.
	auditAuthFailureRowsPerMinute = 10

	// auditMaxAuthFailureAddresses is the most addresses whose rejected
	// requests are counted at once.
	auditMaxAuthFailureAddresses = 10000
)

// auditSensitiveReads are the reads that are audited: the ones whose answer
// carries a credential, the usage of the service or the detail of a request,
// and the tests, which call the upstream with a credential.
var auditSensitiveReads = map[string]struct{}{
	"/api/channels/":                            {},
	"/api/channels/all":                         {},
	"/api/channels/search":                      {},
	"/api/channels/test":                        {},
	"/api/channel/:id":                          {},
	"/api/channel/:id/test":                     {},
	"/api/channel/:id/test/*model":              {},
	"/api/group_channels/":                      {},
	"/api/group_channels/search":                {},
	"/api/group_channel/:id":                    {},
	"/api/group_channel/:id/test":               {},
	"/api/group_channel/:id/test/*model":        {},
	"/api/group_channel/:id/tests":              {},
	"/api/group/:group/channels/":               {},
	"/api/group/:group/channels/search":         {},
	"/api/group/:group/channel/:id":             {},
	"/api/group/:group/channel/:id/test":        {},
	"/api/group/:group/channel/:id/test/*model": {},
	"/api/group/:group/channel/:id/tests":       {},

	"/api/tokens/":             {},
	"/api/tokens/search":       {},
	"/api/tokens/:id":          {},
	"/api/token/:group":        {},
	"/api/token/:group/search": {},
	"/api/token/:group/:id":    {},

	"/api/logs/export":                             {},
	"/api/logs/group_channel/export":               {},
	"/api/logs/detail/:log_id":                     {},
	"/api/logs/group_channel/detail/:log_id":       {},
	"/api/log/:group/export":                       {},
	"/api/log/:group/group_channel/export":         {},
	"/api/log/:group/detail/:log_id":               {},
	"/api/log/:group/group_channel/detail/:log_id": {},

	"/api/mcp/publics/":         {},
	"/api/mcp/publics/all":      {},
	"/api/mcp/public/:id":       {},
	"/api/mcp/group/:group":     {},
	"/api/mcp/group/all":        {},
	"/api/mcp/group/:group/:id": {},
	"/api/embedmcp/":            {},

	"/api/test-embedmcp/:id/sse":         {},
	"/api/test-embedmcp/:id":             {},
	"/api/test-publicmcp/:group/:id/sse": {},

	"/api/mcp/public/:id/group/:group/params": {},
	"/api/group/:group/mcp/":                  {},
	"/api/group/:group/mcp/:id":               {},
}

// auditQueryWrites are the routes that read with a write method: a list of
// conditions does not fit a query string. They are the only writes that are
// not audited.
var auditQueryWrites = map[string]struct{}{
	"/api/channels/batch_info":                       {},
	"/api/group_channels/batch_info":                 {},
	"/api/group/:group/channels/batch_info":          {},
	"/api/model_configs/contains":                    {},
	"/api/group/:group/scope_model_configs/contains": {},
	"/api/monitor/batch_group_token_metrics":         {},
}

// AuditAdminAPI keeps a record of the audited calls of the admin API, the
// ones that were rejected included. It runs before the authentication, which
// ends a rejected request.
func AuditAdminAPI() gin.HandlerFunc {
	return func(c *gin.Context) {
		action, resource, audited := AuditRoute(
			c.Request.Method,
			c.FullPath(),
			c.Request.URL.Query(),
		)
		if !audited {
			c.Next()

			return
		}

		body := captureAuditBody(c)

		// The record of a call that panics is written too, before the recovery
		// of the server answers it with a 500.
		defer func() {
			if failure := recover(); failure != nil {
				recordAudit(c, action, resource, body, http.StatusInternalServerError)
				panic(failure)
			}

			recordAudit(c, action, resource, body, c.Writer.Status())
		}()

		c.Next()
	}
}

// AuditRoute tells whether a call to the admin API is audited, and names the
// action and the resource it is audited as: every write, save for the ones
// that only read, and among the reads the sensitive ones.
func AuditRoute(method, route string, query url.Values) (action, resource string, audited bool) {
	resource = auditResource(route)
	if resource == "" {
		return "", "", false
	}

	switch method {
	case http.MethodGet, http.MethodHead:
		_, audited = auditSensitiveReads[route]
		// A list of logs is audited when it asks for the detail of the requests,
		// which carries their content.
		audited = audited || (resource == "log" && asksForDetail(query))
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		_, audited = auditQueryWrites[route]
		audited = !audited
	default:
		return "", "", false
	}

	if !audited {
		return "", "", false
	}

	return auditAction(method, route, resource), resource, true
}

// asksForDetail tells whether a read of the logs asks for the detail of the
// requests, the way the handlers of the logs read the parameter.
func asksForDetail(query url.Values) bool {
	detail, _ := strconv.ParseBool(query.Get("include_detail"))

	return detail
}

// under reports whether a route is the prefix itself or lies below it.
func under(route, prefix string) bool {
	return route == prefix || strings.HasPrefix(route, prefix+"/")
}

// auditResources names the resource of the routes below a prefix. The routes
// of a group come before the group itself, and the first match wins.
var auditResources = []struct {
	prefix   string
	resource string
}{
	{"/api/group/:group/channel", "group_channel"},
	{"/api/group/:group/channels", "group_channel"},
	{"/api/channel", "channel"},
	{"/api/channels", "channel"},
	{"/api/group_channel", "group_channel"},
	{"/api/group_channels", "group_channel"},
	{"/api/token", "token"},
	{"/api/tokens", "token"},
	{"/api/model_config", "model_config"},
	{"/api/model_configs", "model_config"},
	{"/api/group/:group/model_config", "model_config"},
	{"/api/group/:group/model_configs", "model_config"},
	{"/api/group/:group/scope_model_config", "model_config"},
	{"/api/group/:group/scope_model_configs", "model_config"},
	{"/api/group/:group/mcp", "mcp"},
	{"/api/option", "option"},
	{"/api/mcp", "mcp"},
	{"/api/embedmcp", "mcp"},
	{"/api/test-embedmcp", "mcp"},
	{"/api/test-publicmcp", "mcp"},
	{"/api/log", "log"},
	{"/api/logs", "log"},
	{"/api/monitor", "monitor"},
	{"/api/group", "group"},
	{"/api/groups", "group"},
}

// auditResource names what a route reads or changes. An empty name leaves the
// route out of the audit.
func auditResource(route string) string {
	for _, candidate := range auditResources {
		if under(route, candidate.prefix) {
			return candidate.resource
		}
	}

	return ""
}

// auditActions names the routes whose action does not follow from their method
// and their last segment.
var auditActions = map[string]string{
	// The collection is deleted as a whole.
	"DELETE /api/group/:group/model_configs/": "delete_batch",
	// The two routes of a public MCP swap the usual meaning of their methods.
	"POST /api/mcp/public/:id": "update",
	"PUT /api/mcp/public/:id":  "save",
}

// auditAction names what a call does to its resource.
func auditAction(method, route, resource string) string {
	_, leaf := path.Split(strings.TrimSuffix(route, "/"))

	if action, ok := auditActions[method+" "+route]; ok {
		return action
	}

	switch {
	case leaf == "batch_delete":
		return "delete_batch"
	case leaf == "status", leaf == "batch_status":
		return "set_status"
	case leaf == "rotate":
		return "rotate"
	case leaf == "name":
		return "rename"
	case strings.HasSuffix(route, "/import/oneapi"):
		return "import"
	case strings.Contains(route, "test"):
		return "test"
	case leaf == "export":
		return "export"
	case strings.Contains(route, "/detail/"):
		return "detail"
	case leaf == "search":
		return "search"
	case method == http.MethodDelete && resource == "monitor":
		return "clear"
	case method == http.MethodDelete:
		return "delete"
	case method == http.MethodPut, method == http.MethodPatch:
		return "update"
	case method == http.MethodPost:
		return auditPostAction(route, resource)
	case strings.HasSuffix(route, "/:id"), leaf == "params":
		return "read"
	default:
		return "list"
	}
}

// auditPostAction names what a POST does: the admin API uses it to create, to
// save and to update alike.
func auditPostAction(route, resource string) string {
	_, leaf := path.Split(strings.TrimSuffix(route, "/"))

	switch resource {
	case "channel", "group_channel":
		// The plural route takes a list, the other one a single channel.
		if strings.HasSuffix(leaf, "s") {
			return "create_batch"
		}

		return "create"
	case "token":
		return "create"
	case "group":
		if leaf == "rpm_ratio" || leaf == "tpm_ratio" {
			return "update"
		}

		return "create"
	case "option":
		return "update"
	case "mcp":
		if route == "/api/mcp/public/" || route == "/api/mcp/group/:group" {
			return "create"
		}

		return "save"
	default:
		return "save"
	}
}

// auditIdentifiers names the resource a call is about: its id, and the group
// it belongs to. The route of a group's resources names the group before its
// other parameters, or ends with it.
func auditIdentifiers(c *gin.Context, route, resource string) (id, group string) {
	if resource != "group" &&
		(strings.Contains(route, "/:group/") || strings.HasSuffix(route, "/:group")) {
		group = c.Param("group")
	}

	switch resource {
	case "group":
		id = c.Param("group")
	case "model_config":
		id = strings.TrimPrefix(c.Param("model"), "/")
	case "option":
		id = c.Param("key")
	default:
		id = c.Param("id")
		if id == "" {
			id = c.Param("log_id")
		}
	}

	return common.TruncateByRune(id, auditMaxResourceIDLength),
		common.TruncateByRune(group, auditMaxResourceIDLength)
}

// auditBody keeps a copy of the JSON body of a request while its handler
// reads it.
type auditBody struct {
	io.ReadCloser

	kept  bytes.Buffer
	seen  int
	limit int
}

// captureAuditBody wraps the JSON body of an audited request, if it has one.
func captureAuditBody(c *gin.Context) *auditBody {
	if c.Request.Body == nil || c.Request.Body == http.NoBody ||
		!common.IsJSONContentType(c.Request.Header.Get("Content-Type")) {
		return nil
	}

	body := &auditBody{ReadCloser: c.Request.Body, limit: auditMaxBodyLength}
	c.Request.Body = body

	return body
}

func (b *auditBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)

	b.seen += n

	if room := b.limit - b.kept.Len(); room > 0 {
		b.kept.Write(p[:min(n, room)])
	}

	return n, err
}

// auditDetail returns the body of a call as its record keeps it.
func auditDetail(body *auditBody, resource string) string {
	if body == nil || body.seen == 0 {
		return ""
	}

	if body.seen > body.limit {
		return audit.Oversized
	}

	// The keys of the body of an option update name options.
	if resource == "option" {
		return audit.SanitizeOptions(body.kept.Bytes(), auditMaxDetailLength)
	}

	return audit.SanitizeJSON(body.kept.Bytes(), auditMaxDetailLength)
}

// auditOptionKey reads the name of the option an update is about from the
// body, for the routes whose path does not carry it.
func auditOptionKey(body *auditBody) string {
	if body == nil || body.seen == 0 || body.seen > body.limit {
		return ""
	}

	node, err := common.GetValidatedJSONNode(body.kept.Bytes())
	if err != nil {
		return ""
	}

	name, err := node.Get("key").String()
	if err != nil {
		return ""
	}

	return common.TruncateByRune(name, auditMaxResourceIDLength)
}

func recordAudit(c *gin.Context, action, resource string, body *auditBody, status int) {
	_, allowed := c.Get(Token)

	actor := model.AuditActorAnonymous
	if allowed {
		actor = model.AuditActorAdminKey
	}

	id, group := auditIdentifiers(c, c.FullPath(), resource)
	if id == "" && resource == "option" {
		id = auditOptionKey(body)
	}

	entry := &model.AuditLog{
		Actor:         actor,
		Action:        action,
		ResourceType:  resource,
		ResourceID:    id,
		GroupID:       group,
		Method:        c.Request.Method,
		Path:          common.TruncateByRune(c.Request.URL.Path, auditMaxPathLength),
		Route:         c.FullPath(),
		Query:         audit.SanitizeQuery(c.Request.URL.Query(), auditMaxQueryLength),
		StatusCode:    status,
		IP:            c.ClientIP(),
		XForwardedFor: GetXForwardedFor(c),
		UserAgent:     common.TruncateByRune(c.Request.UserAgent(), auditMaxUserAgentLength),
		RequestID:     GetRequestID(c),
	}

	if allowed {
		entry.Detail = auditDetail(body, resource)
	} else {
		recorded, alert := authFailures.record(entry.IP, time.Now())
		if !recorded {
			return
		}

		if alert {
			alertAuthFailures(entry)
		}
	}

	if requestAt := GetRequestAt(c); !requestAt.IsZero() {
		entry.CreatedAt = requestAt
		entry.LatencyMs = time.Since(requestAt).Milliseconds()
	}

	if model.DB == nil {
		return
	}

	err := model.RecordAuditLog(entry)
	if err != nil {
		notify.ErrorThrottle(
			"auditLogWrite",
			time.Minute*5,
			"failed to write the audit log of the admin API",
			err.Error(),
		)
	}
}

func alertAuthFailures(entry *model.AuditLog) {
	message := fmt.Sprintf(
		"Last rejected: %s %s; user agent: %s",
		entry.Method,
		entry.Path,
		entry.UserAgent,
	)
	if entry.XForwardedFor != "" {
		message += "; X-Forwarded-For: " + entry.XForwardedFor
	}

	notify.Warn(
		fmt.Sprintf(
			"Admin API: %d or more requests of %s failed to authenticate in %s",
			auditAuthFailureAlertAt,
			entry.IP,
			auditAuthFailureWindow,
		),
		message,
	)
}

// authFailures counts the rejected requests of the admin API by address.
var authFailures = &authFailureTracker{}

type authFailureTracker struct {
	mu        sync.Mutex
	addresses map[string]*authFailureCount

	// alertLock is the lock an alert holds for the alert gap.
	alertLock string
}

type authFailureCount struct {
	// since is the start of the window the attempts are counted over.
	since time.Time

	attempts int
	alerted  bool

	minuteSince time.Time
	rows        int
}

// record counts a rejected request of an address. It reports whether the
// request gets a record, and whether the address reached the number of
// attempts that raises an alert.
func (t *authFailureTracker) record(address string, now time.Time) (recorded, alert bool) {
	if t.alertLock == "" {
		t.alertLock = "audit_auth_failure_alert"
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.addresses == nil {
		t.addresses = make(map[string]*authFailureCount)
	}

	count := t.addresses[address]
	if count == nil {
		if len(t.addresses) >= auditMaxAuthFailureAddresses {
			t.sweep(now)

			if len(t.addresses) >= auditMaxAuthFailureAddresses {
				return false, false
			}
		}

		count = &authFailureCount{}
		t.addresses[address] = count
	}

	if now.Sub(count.since) >= auditAuthFailureWindow {
		count.since = now
		count.attempts = 0
		count.alerted = false
	}

	if now.Sub(count.minuteSince) >= time.Minute {
		count.minuteSince = now
		count.rows = 0
	}

	count.attempts++

	if count.rows < auditAuthFailureRowsPerMinute {
		count.rows++
		recorded = true
	}

	if count.attempts >= auditAuthFailureAlertAt && !count.alerted &&
		trylock.MemLock(t.alertLock, auditAuthFailureAlertGap) {
		count.alerted = true
		alert = true
	}

	return recorded, alert
}

// sweep forgets the addresses whose window is over.
func (t *authFailureTracker) sweep(now time.Time) {
	for address, count := range t.addresses {
		if now.Sub(count.since) >= auditAuthFailureWindow {
			delete(t.addresses, address)
		}
	}
}
