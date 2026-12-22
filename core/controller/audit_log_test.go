//nolint:testpackage
package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

func TestGetAuditLogs(t *testing.T) {
	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "audit-logs.db"))
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))

	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB := model.DB
	model.DB = db

	t.Cleanup(func() {
		model.DB = previousDB

		require.NoError(t, sqlDB.Close())
	})

	now := time.Now()

	for _, entry := range []*model.AuditLog{
		{
			Actor: model.AuditActorAdminKey, Action: "update", ResourceType: "channel",
			ResourceID: "12", Method: http.MethodPut, Path: "/api/channel/12",
			Route: "/api/channel/:id", StatusCode: http.StatusOK, IP: "192.0.2.1",
			Detail: `{"key":"<set>"}`, CreatedAt: now.Add(-time.Hour),
		},
		{
			Actor: model.AuditActorAdminKey, Action: "rotate", ResourceType: "token",
			ResourceID: "7", GroupID: "team-a", CreatedAt: now.Add(-2 * time.Hour),
		},
		{
			// Out of the default range of the last thirty days.
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "channel",
			ResourceID: "12", StatusCode: http.StatusUnauthorized, IP: "203.0.113.5",
			CreatedAt: now.Add(-40 * 24 * time.Hour),
		},
	} {
		require.NoError(t, model.RecordAuditLog(entry))
	}

	until := func(t time.Time) string {
		return strconv.FormatInt(t.UnixMilli(), 10)
	}

	for _, tc := range []struct {
		name      string
		query     string
		wantIDs   []string
		wantTotal int64
	}{
		{
			name:      "the last thirty days by default",
			wantIDs:   []string{"7", "12"},
			wantTotal: 2,
		},
		{
			name:      "filtered by resource",
			query:     "resource_type=channel",
			wantIDs:   []string{"12"},
			wantTotal: 1,
		},
		{
			name:      "filtered by group",
			query:     "group=team-a",
			wantIDs:   []string{"7"},
			wantTotal: 1,
		},
		{
			name:      "filtered by address",
			query:     "ip=203.0.113.5&end_timestamp=" + until(now.Add(-35*24*time.Hour)),
			wantIDs:   []string{"12"},
			wantTotal: 1,
		},
		{
			// A range is at most thirty days long; an earlier one is asked
			// for with its end.
			name:      "a range that lies further back",
			query:     "end_timestamp=" + until(now.Add(-35*24*time.Hour)),
			wantIDs:   []string{"12"},
			wantTotal: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodGet,
				"/api/audit_logs/?"+tc.query,
				nil,
			)

			GetAuditLogs(c)

			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

			var response struct {
				Success bool                     `json:"success"`
				Data    model.GetAuditLogsResult `json:"data"`
			}

			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))

			require.True(t, response.Success)
			require.Equal(t, tc.wantTotal, response.Data.Total)

			ids := make([]string, 0, len(response.Data.AuditLogs))

			for _, entry := range response.Data.AuditLogs {
				ids = append(ids, entry.ResourceID)
			}

			require.Equal(t, tc.wantIDs, ids)
		})
	}
}
