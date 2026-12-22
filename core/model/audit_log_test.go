package model_test

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAuditLogDB(t *testing.T) *gorm.DB {
	t.Helper()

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

	return db
}

func auditLogIDs(logs []*model.AuditLog) []string {
	ids := make([]string, 0, len(logs))

	for _, entry := range logs {
		ids = append(ids, entry.ResourceType+"/"+entry.ResourceID)
	}

	return ids
}

func TestGetAuditLogsFiltersAndPages(t *testing.T) {
	setupAuditLogDB(t)

	twoDaysAgo := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	now := time.Now().Truncate(time.Second)

	for _, entry := range []*model.AuditLog{
		{
			Actor: model.AuditActorAdminKey, Action: "update", ResourceType: "channel",
			ResourceID: "12", CreatedAt: twoDaysAgo,
		},
		{
			Actor: model.AuditActorAdminKey, Action: "delete", ResourceType: "channel",
			ResourceID: "13", CreatedAt: now,
		},
		{
			Actor: model.AuditActorAdminKey, Action: "update", ResourceType: "token",
			ResourceID: "7", GroupID: "team-a", CreatedAt: now,
		},
		{
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "channel",
			ResourceID: "12", IP: "203.0.113.5", StatusCode: 401, CreatedAt: now,
		},
	} {
		require.NoError(t, model.RecordAuditLog(entry))
	}

	for _, tc := range []struct {
		name   string
		filter model.AuditLogFilter
		want   []string
	}{
		{
			name: "everything",
			want: []string{"channel/12", "token/7", "channel/13", "channel/12"},
		},
		{
			name:   "by resource",
			filter: model.AuditLogFilter{ResourceType: "channel"},
			want:   []string{"channel/12", "channel/13", "channel/12"},
		},
		{
			name:   "by resource and id",
			filter: model.AuditLogFilter{ResourceType: "channel", ResourceID: "13"},
			want:   []string{"channel/13"},
		},
		{
			name:   "by action",
			filter: model.AuditLogFilter{Action: "update"},
			want:   []string{"token/7", "channel/12"},
		},
		{
			name:   "by group",
			filter: model.AuditLogFilter{Group: "team-a"},
			want:   []string{"token/7"},
		},
		{
			name:   "by address",
			filter: model.AuditLogFilter{IP: "203.0.113.5"},
			want:   []string{"channel/12"},
		},
		{
			name:   "by actor",
			filter: model.AuditLogFilter{Actor: model.AuditActorAnonymous},
			want:   []string{"channel/12"},
		},
		{
			name:   "since a day ago",
			filter: model.AuditLogFilter{StartAt: now.Add(-24 * time.Hour)},
			want:   []string{"channel/12", "token/7", "channel/13"},
		},
		{
			name:   "until a day ago",
			filter: model.AuditLogFilter{EndAt: now.Add(-24 * time.Hour)},
			want:   []string{"channel/12"},
		},
		{
			name:   "nothing matches",
			filter: model.AuditLogFilter{ResourceType: "mcp"},
			want:   []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := model.GetAuditLogs(1, 10, tc.filter)
			require.NoError(t, err)
			require.Equal(t, int64(len(tc.want)), result.Total)
			require.Equal(t, tc.want, auditLogIDs(result.AuditLogs))
		})
	}
}

func TestGetAuditLogsPages(t *testing.T) {
	setupAuditLogDB(t)

	for range 25 {
		entry := &model.AuditLog{
			Actor:        model.AuditActorAdminKey,
			Action:       "update",
			ResourceType: "channel",
		}

		require.NoError(t, model.RecordAuditLog(entry))
	}

	// The defaults and the ceiling are the ones of every list of the admin API.
	for _, tc := range []struct {
		name          string
		page, perPage int
		wantSize      int
	}{
		{name: "defaults to the first page of ten", page: 0, perPage: 0, wantSize: 10},
		{name: "third page", page: 3, perPage: 10, wantSize: 5},
		{name: "beyond the last page", page: 4, perPage: 10, wantSize: 0},
		{name: "a page is at most a hundred", page: 1, perPage: 1000, wantSize: 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := model.GetAuditLogs(tc.page, tc.perPage, model.AuditLogFilter{})
			require.NoError(t, err)
			require.Equal(t, int64(25), result.Total)
			require.Len(t, result.AuditLogs, tc.wantSize)
		})
	}
}

func TestCleanAuditLogDropsTheRejectedRequestsOutOfRetention(t *testing.T) {
	setupAuditLogDB(t)

	for _, entry := range []*model.AuditLog{
		{
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "channel",
			CreatedAt: time.Now().Add(-model.AuditLogAnonymousRetention - time.Hour),
		},
		{
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "token",
			CreatedAt: time.Now().Add(-model.AuditLogAnonymousRetention - time.Minute),
		},
		{
			// The records of the requests that were allowed are kept for good.
			Actor: model.AuditActorAdminKey, Action: "delete", ResourceType: "channel",
			CreatedAt: time.Now().Add(-400 * 24 * time.Hour),
		},
		{
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "group",
			CreatedAt: time.Now().Add(-24 * time.Hour),
		},
	} {
		require.NoError(t, model.RecordAuditLog(entry))
	}

	// A batch at a time, until nothing is left to delete.
	deleted, err := model.CleanAuditLog(1)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)

	deleted, err = model.CleanAuditLog(1)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)

	deleted, err = model.CleanAuditLog(1)
	require.NoError(t, err)
	require.Equal(t, int64(0), deleted)

	result, err := model.GetAuditLogs(1, 10, model.AuditLogFilter{})
	require.NoError(t, err)

	require.Equal(t,
		[]string{"group/", "channel/"},
		auditLogIDs(result.AuditLogs),
	)
}

func TestRecordAuditLogKeepsEveryField(t *testing.T) {
	setupAuditLogDB(t)

	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	recorded := &model.AuditLog{
		Actor:         model.AuditActorAdminKey,
		Action:        "update",
		ResourceType:  "group_channel",
		ResourceID:    "12",
		GroupID:       "team-a",
		Method:        "PUT",
		Path:          "/api/group/team-a/channel/12",
		Route:         "/api/group/:group/channel/:id",
		Query:         "key=<set>",
		StatusCode:    http.StatusOK,
		IP:            "192.0.2.1",
		XForwardedFor: "203.0.113.7, 198.51.100.9",
		UserAgent:     "audit-test-agent/1.0",
		RequestID:     "1234567890123456",
		LatencyMs:     17,
		Detail:        `{"key":"<set>"}`,
		CreatedAt:     at,
	}

	require.NoError(t, model.RecordAuditLog(recorded))

	result, err := model.GetAuditLogs(1, 10, model.AuditLogFilter{ResourceType: "group_channel"})
	require.NoError(t, err)
	require.Len(t, result.AuditLogs, 1)

	kept := result.AuditLogs[0]

	require.Positive(t, kept.ID)

	// The database hands the time back in UTC.
	recorded.ID = kept.ID
	recorded.CreatedAt = recorded.CreatedAt.UTC()
	kept.CreatedAt = kept.CreatedAt.UTC()

	require.Equal(t, *recorded, *kept)
}
