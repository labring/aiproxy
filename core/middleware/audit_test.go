//nolint:testpackage
package middleware

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

const (
	auditTestAdminKey = "the-admin-key"
	auditTestClientIP = "192.0.2.1"
)

// auditNotifier keeps what the notifier was asked to send.
type auditNotifier struct {
	mu   sync.Mutex
	sent []string
}

func (n *auditNotifier) Notify(level notify.Level, title, message string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.sent = append(n.sent, string(level)+": "+title)
}

func (n *auditNotifier) NotifyThrottle(
	level notify.Level,
	_ string,
	_ time.Duration,
	title, message string,
) {
	n.Notify(level, title, message)
}

func (n *auditNotifier) messages() []string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return append([]string(nil), n.sent...)
}

// setupAuditTest answers the audited routes of a small part of the admin API,
// the audit and the authentication in front of them, keeps the records in a
// database of their own, and also returns the instant it dates a request by.
func setupAuditTest(t *testing.T) (*gin.Engine, *auditNotifier, time.Time) {
	t.Helper()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "audit.db"))
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))

	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB, previousAdminKey := model.DB, config.AdminKey
	previousTracker, previousMode := authFailures, gin.Mode()

	model.DB = db
	config.AdminKey = auditTestAdminKey
	// Every test counts the failures of its addresses on its own.
	authFailures = &authFailureTracker{alertLock: "audit-test:" + t.Name()}

	notifier := &auditNotifier{}
	notify.SetDefaultNotifier(notifier)

	gin.SetMode(gin.TestMode)

	t.Cleanup(func() {
		model.DB = previousDB
		config.AdminKey = previousAdminKey
		authFailures = previousTracker

		notify.SetDefaultNotifier(&notify.StdNotifier{})
		gin.SetMode(previousMode)

		require.NoError(t, sqlDB.Close())
	})

	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies(nil))

	// The requests of the test arrived two seconds before they are answered.
	requestAt := time.Now().Truncate(time.Second).Add(-2 * time.Second)

	// The recovery comes first, as it does on the server.
	engine.Use(GinRecoveryHandler, GuardForwardedHeaders(), func(c *gin.Context) {
		SetRequestID(c, "1234567890123456")
		SetRequestAt(c, requestAt)
		c.Next()
	})

	api := engine.Group("/api")
	api.Use(AuditAdminAPI(), AdminAuth)

	// readBody stands for a handler that binds the JSON body of the request.
	readBody := func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.String(http.StatusBadRequest, err.Error())

			return
		}

		c.String(http.StatusOK, "%d", len(body))
	}

	api.GET("/channel/:id", func(c *gin.Context) { c.String(http.StatusOK, "channel") })
	api.PUT("/channel/:id", readBody)
	api.POST("/group/:group/channel/", readBody)
	api.POST("/channel/test-preview", readBody)
	api.GET("/channels/search", func(c *gin.Context) { c.String(http.StatusOK, "channels") })

	// Their routes end with the group.
	api.POST("/token/:group", readBody)
	api.GET("/token/:group", func(c *gin.Context) { c.String(http.StatusOK, "tokens") })

	api.PUT("/option/", readBody)
	api.PUT("/option/:key", readBody)
	api.POST("/option/batch", readBody)

	api.GET("/log/:group/search", func(c *gin.Context) { c.String(http.StatusOK, "logs") })
	api.GET("/logs/search", func(c *gin.Context) { c.String(http.StatusOK, "logs") })

	// A call that fails after its body was read.
	api.PUT("/token/panic", func(c *gin.Context) {
		_, _ = io.ReadAll(c.Request.Body)

		panic("the handler failed")
	})

	// The routes that leave no record.
	api.GET("/dashboard/", func(c *gin.Context) { c.String(http.StatusOK, "dashboard") })
	api.POST("/channels/batch_info", readBody)

	return engine, notifier, requestAt
}

// auditCall sends a request the way a client of the admin API would.
func auditCall(
	engine *gin.Engine,
	method, target, body string,
	headers map[string]string,
) *httptest.ResponseRecorder {
	var reader io.Reader

	if body != "" {
		reader = strings.NewReader(body)
	}

	request := httptest.NewRequestWithContext(context.Background(), method, target, reader)
	request.Header.Set("User-Agent", "audit-test-agent/1.0")

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)

	return response
}

func auditCallAsAdmin(engine *gin.Engine, method, target, body string) *httptest.ResponseRecorder {
	headers := map[string]string{"Authorization": auditTestAdminKey}
	if body != "" {
		headers["Content-Type"] = "application/json"
	}

	return auditCall(engine, method, target, body, headers)
}

func auditRows(t *testing.T) []*model.AuditLog {
	t.Helper()

	result, err := model.GetAuditLogs(1, 100, model.AuditLogFilter{})
	require.NoError(t, err)

	return result.AuditLogs
}

func TestAuditAdminAPIRecordsAWrite(t *testing.T) {
	engine, notifier, requestAt := setupAuditTest(t)

	body := `{"name": "openai", "key": "sk-live-123", "type": 1, "models": ["gpt-4o"]}`

	response := auditCallAsAdmin(
		engine,
		http.MethodPut,
		"/api/channel/12?key=sk-channel&name=openai",
		body,
	)
	// The handler read the whole body.
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, strconv.Itoa(len(body)), response.Body.String())

	rows := auditRows(t)
	require.Len(t, rows, 1)

	row := rows[0]
	require.Equal(t, model.AuditActorAdminKey, row.Actor)
	require.Equal(t, "update", row.Action)
	require.Equal(t, "channel", row.ResourceType)
	require.Equal(t, "12", row.ResourceID)
	require.Equal(t, http.MethodPut, row.Method)
	require.Equal(t, "/api/channel/12", row.Path)
	require.Equal(t, "/api/channel/:id", row.Route)
	require.Equal(t, "key=<set>&name=openai", row.Query)
	require.Equal(t, http.StatusOK, row.StatusCode)
	require.Equal(t, auditTestClientIP, row.IP)
	require.Equal(t, "1234567890123456", row.RequestID)
	require.Equal(t, "audit-test-agent/1.0", row.UserAgent)

	// The record is dated by the arrival of the request and timed to its end.
	require.True(t, row.CreatedAt.Equal(requestAt))
	require.GreaterOrEqual(t, row.LatencyMs, int64(2000))
	require.JSONEq(t,
		`{"name": "openai", "key": "<set>", "type": 1, "models": ["gpt-4o"]}`,
		row.Detail,
	)

	require.Empty(t, notifier.messages())
}

func TestAuditAdminAPIKeepsTheForwardedForListAndTheQueryOfAnAddress(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	response := auditCall(
		engine,
		http.MethodGet,
		"/api/channels/search?keyword=openai",
		"",
		map[string]string{
			"Authorization":   auditTestAdminKey,
			"X-Forwarded-For": "203.0.113.7, 198.51.100.9",
		},
	)
	require.Equal(t, http.StatusOK, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	require.Equal(t, "search", rows[0].Action)
	require.Equal(t, auditTestClientIP, rows[0].IP)
	require.Equal(t, "203.0.113.7, 198.51.100.9", rows[0].XForwardedFor)
	require.Equal(t, "keyword=openai", rows[0].Query)
	require.Empty(t, rows[0].Detail)
}

func TestAuditAdminAPIRecordsTheGroupOfAResource(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	response := auditCallAsAdmin(
		engine,
		http.MethodPost,
		"/api/group/team-a/channel/",
		`{"channel_id": 12, "key": "sk-live-123"}`,
	)
	require.Equal(t, http.StatusOK, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	require.Equal(t, "group_channel", rows[0].ResourceType)
	require.Equal(t, "create", rows[0].Action)
	require.Equal(t, "team-a", rows[0].GroupID)
	require.Empty(t, rows[0].ResourceID)
	require.JSONEq(t, `{"channel_id": 12, "key": "<set>"}`, rows[0].Detail)

	// The routes of a group's tokens end with the group.
	calls := []struct {
		method, target, body, action string
	}{
		{http.MethodPost, "/api/token/team-a", `{"name": "team-a-token"}`, "create"},
		{http.MethodGet, "/api/token/team-a", "", "list"},
	}

	for i, call := range calls {
		require.Equal(t, http.StatusOK,
			auditCallAsAdmin(engine, call.method, call.target, call.body).Code)

		// The records come latest first.
		rows = auditRows(t)
		require.Len(t, rows, i+2)

		require.Equal(t, "token", rows[0].ResourceType)
		require.Equal(t, call.action, rows[0].Action)
		require.Equal(t, "team-a", rows[0].GroupID)
	}
}

func TestAuditAdminAPIRecordsATestWithAnUnsavedKey(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	response := auditCallAsAdmin(
		engine,
		http.MethodPost,
		"/api/channel/test-preview",
		`{"key": "sk-unsaved", "base_url": "https://api.example.com/v1", "model": "gpt-4o"}`,
	)
	require.Equal(t, http.StatusOK, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	require.Equal(t, "test", rows[0].Action)
	require.JSONEq(t,
		`{"key": "<set>", "base_url": "https://api.example.com/v1", "model": "gpt-4o"}`,
		rows[0].Detail,
	)
}

func TestAuditAdminAPINamesTheOptionOfAnUpdate(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	responses := []*httptest.ResponseRecorder{
		auditCallAsAdmin(engine, http.MethodPut, "/api/option/",
			`{"key": "LogStorageHours", "value": "0"}`),
		auditCallAsAdmin(engine, http.MethodPost, "/api/option/batch",
			`{"LogStorageHours": "0", "RetryTimes": "3"}`),
		auditCallAsAdmin(engine, http.MethodPut, "/api/option/RetryTimes", `"3"`),
	}

	for _, response := range responses {
		require.Equal(t, http.StatusOK, response.Code)
	}

	rows := auditRows(t)
	require.Len(t, rows, 3)

	// The records come latest first. The key of the body names an option, and
	// is kept: it tells which option was changed.
	for i, want := range []struct{ id, detail string }{
		{"RetryTimes", `"3"`},
		{"", `{"LogStorageHours": "0", "RetryTimes": "3"}`},
		{"LogStorageHours", `{"key": "LogStorageHours", "value": "0"}`},
	} {
		require.Equal(t, "option", rows[i].ResourceType)
		require.Equal(t, "update", rows[i].Action)
		require.Equal(t, want.id, rows[i].ResourceID, i)
		require.JSONEq(t, want.detail, rows[i].Detail, i)
	}
}

func TestAuditAdminAPIRecordsACallThatPanics(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	// The recovery of the server answers 500, once the record is written.
	response := auditCallAsAdmin(engine, http.MethodPut, "/api/token/panic", `{"name": "team-a"}`)
	require.Equal(t, http.StatusInternalServerError, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	require.Equal(t, "token", rows[0].ResourceType)
	require.Equal(t, http.StatusInternalServerError, rows[0].StatusCode)
	require.JSONEq(t, `{"name": "team-a"}`, rows[0].Detail)
}

func TestAuditAdminAPIRecordsAListOfTheLogsThatAsksForTheirDetail(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	// The console asks for a list of the logs again and again: it leaves a
	// record only when it asks for the content of the requests.
	require.Equal(t, http.StatusOK,
		auditCallAsAdmin(engine, http.MethodGet, "/api/logs/search?model_name=gpt-4o", "").Code)
	require.Equal(t, http.StatusOK,
		auditCallAsAdmin(engine, http.MethodGet, "/api/logs/search?include_detail=false", "").Code)
	require.Empty(t, auditRows(t))

	require.Equal(
		t,
		http.StatusOK,
		auditCallAsAdmin(
			engine,
			http.MethodGet,
			"/api/log/team-a/search?include_detail=true",
			"",
		).Code,
	)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	require.Equal(t, "log", rows[0].ResourceType)
	require.Equal(t, "search", rows[0].Action)
	require.Equal(t, "team-a", rows[0].GroupID)
	require.Equal(t, "include_detail=true", rows[0].Query)
}

func TestAuditAdminAPILeavesTheOtherRoutesOut(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	require.Equal(t, http.StatusOK,
		auditCallAsAdmin(engine, http.MethodGet, "/api/dashboard/", "").Code)
	require.Equal(t, http.StatusOK,
		auditCallAsAdmin(engine, http.MethodPost, "/api/channels/batch_info", `[1, 2]`).Code)

	require.Empty(t, auditRows(t))
}

func TestAuditAdminAPIRecordsARejectedRequest(t *testing.T) {
	engine, notifier, _ := setupAuditTest(t)

	response := auditCall(
		engine,
		http.MethodPut,
		"/api/channel/12",
		`{"key": "sk-live-123"}`,
		map[string]string{"Authorization": "not-the-admin-key", "Content-Type": "application/json"},
	)
	require.Equal(t, http.StatusUnauthorized, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)

	row := rows[0]
	require.Equal(t, model.AuditActorAnonymous, row.Actor)
	require.Equal(t, http.StatusUnauthorized, row.StatusCode)
	require.Equal(t, "update", row.Action)
	require.Equal(t, "channel", row.ResourceType)
	require.Equal(t, "12", row.ResourceID)
	require.Equal(t, auditTestClientIP, row.IP)
	require.Equal(t, "audit-test-agent/1.0", row.UserAgent)

	// The body of a request that was not allowed is not read.
	require.Empty(t, row.Detail)

	require.Empty(t, notifier.messages())
}

func TestAuditAdminAPIAlertsOnRepeatedRejectionsAndLimitsTheirRecords(t *testing.T) {
	engine, notifier, _ := setupAuditTest(t)

	for range 15 {
		response := auditCall(
			engine,
			http.MethodGet,
			"/api/channel/12?key=a-guess",
			"",
			nil,
		)
		require.Equal(t, http.StatusUnauthorized, response.Code)
	}

	// A rejected request can be sent by anyone: one address gets a bounded
	// number of records a minute.
	rows := auditRows(t)
	require.Len(t, rows, auditAuthFailureRowsPerMinute)

	for _, row := range rows {
		require.Equal(t, model.AuditActorAnonymous, row.Actor)
		require.Equal(t, "read", row.Action)
		require.Equal(t, "key=<set>", row.Query)
	}

	// The attempts of the address are counted up to the alert, once.
	require.Equal(t,
		[]string{
			"warn: " + fmt.Sprintf(
				"Admin API: %d or more requests of %s failed to authenticate in %s",
				auditAuthFailureAlertAt,
				auditTestClientIP,
				auditAuthFailureWindow,
			),
		},
		notifier.messages(),
	)
}

func TestAuthFailureTrackerCountsEachAddressOnItsOwn(t *testing.T) {
	tracker := &authFailureTracker{alertLock: t.Name()}
	start := time.Now()

	recorded, alert := tracker.record("203.0.113.5", start)
	require.True(t, recorded)
	require.False(t, alert)

	for attempt := 2; attempt < auditAuthFailureAlertAt; attempt++ {
		recorded, alert = tracker.record(
			"203.0.113.5",
			start.Add(time.Duration(attempt)*time.Second),
		)
		require.True(t, recorded)
		require.False(t, alert)
	}

	// Another address is not counted with the first one.
	recorded, alert = tracker.record("203.0.113.6", start.Add(3*time.Second))
	require.True(t, recorded)
	require.False(t, alert)

	// The alert goes out when the attempts of the address reach the number.
	recorded, alert = tracker.record("203.0.113.5", start.Add(4*time.Second))
	require.True(t, recorded)
	require.True(t, alert)

	// It goes out once in the window.
	recorded, alert = tracker.record("203.0.113.5", start.Add(5*time.Second))
	require.True(t, recorded)
	require.False(t, alert)
}

func TestAuthFailureTrackerLimitsTheRecordsOfAnAddressPerMinute(t *testing.T) {
	tracker := &authFailureTracker{alertLock: t.Name()}
	start := time.Now()

	for i := range auditAuthFailureRowsPerMinute {
		recorded, _ := tracker.record("203.0.113.5", start.Add(time.Duration(i)*time.Second))
		require.True(t, recorded, i)
	}

	for range 20 {
		recorded, _ := tracker.record("203.0.113.5", start.Add(30*time.Second))
		require.False(t, recorded)
	}

	// The next minute has records of its own, the attempts stay counted.
	recorded, alert := tracker.record("203.0.113.5", start.Add(61*time.Second))
	require.True(t, recorded)
	require.False(t, alert)

	// A new window counts from zero.
	recorded, alert = tracker.record("203.0.113.5", start.Add(auditAuthFailureWindow+time.Second))
	require.True(t, recorded)
	require.False(t, alert)

	tracker.mu.Lock()
	count := tracker.addresses["203.0.113.5"]
	tracker.mu.Unlock()

	require.Equal(t, 1, count.attempts)
}

func TestAuthFailureTrackerForgetsTheAddressesWhoseWindowIsOver(t *testing.T) {
	tracker := &authFailureTracker{alertLock: t.Name()}
	start := time.Now()

	for i := range auditMaxAuthFailureAddresses {
		tracker.record(fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255), start)
	}

	tracker.mu.Lock()
	full := len(tracker.addresses)
	tracker.mu.Unlock()

	require.Equal(t, auditMaxAuthFailureAddresses, full)

	// Once the addresses counted fill the tracker, the ones whose window is
	// over make room.
	recorded, _ := tracker.record("198.51.100.1", start.Add(auditAuthFailureWindow+time.Second))
	require.True(t, recorded)

	tracker.mu.Lock()
	kept := len(tracker.addresses)
	tracker.mu.Unlock()

	require.Equal(t, 1, kept)
}

func TestAuditAdminAPIRecordsNoBodyThatIsNotJSON(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	response := auditCall(
		engine,
		http.MethodPut,
		"/api/channel/12",
		"name=openai",
		map[string]string{
			"Authorization": auditTestAdminKey,
			"Content-Type":  "text/plain",
		},
	)
	require.Equal(t, http.StatusOK, response.Code)

	rows := auditRows(t)
	require.Len(t, rows, 1)
	require.Empty(t, rows[0].Detail)
}

func TestAuditAdminAPIKeepsARecordWhenTheBodyIsTooLong(t *testing.T) {
	engine, _, _ := setupAuditTest(t)

	models := make([]string, 0, 20000)

	for i := range 20000 {
		models = append(models, `"model-`+strconv.Itoa(i)+`"`)
	}

	body := `{"key": "sk-live-123", "models": [` + strings.Join(models, ",") + `]}`

	response := auditCallAsAdmin(engine, http.MethodPut, "/api/channel/12", body)
	// The handler still got the whole body.
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, strconv.Itoa(len(body)), response.Body.String())

	rows := auditRows(t)
	require.Len(t, rows, 1)
	require.Equal(t, "<oversized>", rows[0].Detail)
}

func TestAuditAdminAPIGoesOnWhenTheRecordCannotBeWritten(t *testing.T) {
	engine, notifier, _ := setupAuditTest(t)

	require.NoError(t, model.DB.Migrator().DropTable(&model.AuditLog{}))

	response := auditCallAsAdmin(engine, http.MethodGet, "/api/channel/12", "")
	require.Equal(t, http.StatusOK, response.Code)

	messages := notifier.messages()
	require.Len(t, messages, 1)
	require.True(t, strings.HasPrefix(messages[0],
		"error: failed to write the audit log of the admin API"), messages[0])
}
