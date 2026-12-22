//nolint:testpackage
package task

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

func TestCleanAuditLogDeletesBatchByBatch(t *testing.T) {
	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "audit-logs.db"))
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))

	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB, previousBatchSize := model.DB, config.GetCleanLogBatchSize()
	model.DB = db

	config.SetCleanLogBatchSize(2)

	t.Cleanup(func() {
		model.DB = previousDB

		config.SetCleanLogBatchSize(previousBatchSize)

		require.NoError(t, sqlDB.Close())
	})

	outOfRetention := time.Now().Add(-model.AuditLogAnonymousRetention - time.Hour)

	for range 5 {
		entry := &model.AuditLog{
			Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "channel",
			CreatedAt: outOfRetention,
		}

		require.NoError(t, model.RecordAuditLog(entry))
	}

	for range 2 {
		entry := &model.AuditLog{
			Actor: model.AuditActorAdminKey, Action: "delete", ResourceType: "channel",
			CreatedAt: outOfRetention,
		}

		require.NoError(t, model.RecordAuditLog(entry))
	}

	entry := &model.AuditLog{
		Actor: model.AuditActorAnonymous, Action: "read", ResourceType: "channel",
		CreatedAt: time.Now(),
	}

	require.NoError(t, model.RecordAuditLog(entry))

	// More than one batch of records is out of retention.
	require.NoError(t, cleanAuditLog())

	var kept int64

	require.NoError(t, db.Model(&model.AuditLog{}).Count(&kept).Error)

	// The records that were allowed and the ones still in retention remain.
	require.Equal(t, int64(3), kept)
}
