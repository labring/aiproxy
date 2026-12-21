package model_test

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

func setupSplitRetentionTestDB(t *testing.T) {
	t.Helper()

	oldLogDB := model.LogDB
	oldDB := model.DB
	oldLog := config.GetLogStorageHours()
	oldRetry := config.GetRetryLogStorageHours()
	oldDetail := config.GetLogDetailStorageHours()
	oldGroupLog := config.GetGroupChannelLogStorageHours()
	oldGroupDetail := config.GetGroupChannelLogDetailStorageHours()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "split_log_retention.db"))
	require.NoError(t, err)

	err = db.AutoMigrate(
		&model.Option{},
		&model.Log{},
		&model.RequestDetail{},
		&model.RetryLog{},
		&model.GroupChannelLog{},
		&model.GroupChannelRequestDetail{},
		&model.GroupChannelRetryLog{},
		&model.StoreV2{},
		&model.GroupChannelStoreV2{},
		&model.AsyncUsageInfo{},
	)
	require.NoError(t, err)

	model.LogDB = db
	model.DB = db

	t.Cleanup(func() {
		model.LogDB = oldLogDB
		model.DB = oldDB

		config.SetLogStorageHours(oldLog)
		config.SetRetryLogStorageHours(oldRetry)
		config.SetLogDetailStorageHours(oldDetail)
		config.SetGroupChannelLogStorageHours(oldGroupLog)
		config.SetGroupChannelLogDetailStorageHours(oldGroupDetail)

		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})
}

func TestBatchRecordLogsSeparatesSystemAndGroupChannelRetention(t *testing.T) {
	setupSplitRetentionTestDB(t)

	t.Setenv("LOG_STORAGE_HOURS", "")
	t.Setenv("RETRY_LOG_STORAGE_HOURS", "")
	t.Setenv("LOG_DETAIL_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "")

	config.SetLogStorageHours(168)
	config.SetRetryLogStorageHours(0)
	config.SetLogDetailStorageHours(24)
	config.SetGroupChannelLogStorageHours(72)
	config.SetGroupChannelLogDetailStorageHours(-1)

	now := time.Now()
	sampleDetail := func() *model.RequestDetail {
		return &model.RequestDetail{
			RequestBody:  `{"model":"gpt-4o"}`,
			ResponseBody: `{"error":"upstream failed"}`,
		}
	}

	// System channel error: both logs and request_details are persisted.
	err := model.BatchRecordLogs(
		now, "req-sys-err", now, time.Time{}, now, "group-sys",
		http.StatusBadGateway, model.ChannelScopeGlobal, 1, "gpt-4o", 1, "tok",
		"/v1/chat/completions", "upstream bad gateway", 1, "127.0.0.1", "", 0,
		sampleDetail(), true, model.Usage{}, model.UsageContext{}, model.Price{}, model.Amount{},
		"", nil, "", "", model.AsyncUsageStatusNone, "", false,
	)
	require.NoError(t, err)

	// Group channel error: main log + error summary content are persisted, but NO detail row.
	err = model.BatchRecordLogs(
		now, "req-team-err", now, time.Time{}, now, "fastgpt:tmb:member-1",
		http.StatusBadGateway, model.ChannelScopeGroup, 10, "gpt-4o", 1, "tok",
		"/v1/chat/completions", "team upstream bad gateway", 1, "127.0.0.1", "", 0,
		sampleDetail(), true, model.Usage{}, model.UsageContext{}, model.Price{}, model.Amount{},
		"", nil, "", "", model.AsyncUsageStatusNone, "", false,
	)
	require.NoError(t, err)

	var sysLogs []model.Log
	require.NoError(t, model.LogDB.Find(&sysLogs).Error)
	require.Len(t, sysLogs, 1)
	require.Equal(t, model.EmptyNullString("upstream bad gateway"), sysLogs[0].Content)

	var sysDetails []model.RequestDetail
	require.NoError(t, model.LogDB.Find(&sysDetails).Error)
	require.Len(t, sysDetails, 1)
	require.Equal(t, `{"error":"upstream failed"}`, sysDetails[0].ResponseBody)

	var groupLogs []model.GroupChannelLog
	require.NoError(t, model.LogDB.Find(&groupLogs).Error)
	require.Len(t, groupLogs, 1)
	require.Equal(t, model.EmptyNullString("team upstream bad gateway"), groupLogs[0].Content)
	require.Equal(t, http.StatusBadGateway, groupLogs[0].Code)

	var groupDetails []model.GroupChannelRequestDetail
	require.NoError(t, model.LogDB.Find(&groupDetails).Error)
	require.Empty(t, groupDetails)

	// Disabling group channel logs (-1) skips group_channel_logs without affecting system logs.
	config.SetGroupChannelLogStorageHours(-1)

	err = model.BatchRecordLogs(
		now, "req-team-disabled", now, time.Time{}, now, "fastgpt:tmb:member-1",
		http.StatusOK, model.ChannelScopeGroup, 10, "gpt-4o", 1, "tok",
		"/v1/chat/completions", "", 1, "127.0.0.1", "", 0,
		nil, true, model.Usage{}, model.UsageContext{}, model.Price{}, model.Amount{},
		"", nil, "", "", model.AsyncUsageStatusNone, "", false,
	)
	require.NoError(t, err)

	err = model.BatchRecordLogs(
		now, "req-sys-ok", now, time.Time{}, now, "group-sys",
		http.StatusOK, model.ChannelScopeGlobal, 1, "gpt-4o", 1, "tok",
		"/v1/chat/completions", "", 1, "127.0.0.1", "", 0,
		nil, true, model.Usage{}, model.UsageContext{}, model.Price{}, model.Amount{},
		"", nil, "", "", model.AsyncUsageStatusNone, "", false,
	)
	require.NoError(t, err)

	require.NoError(t, model.LogDB.Find(&groupLogs).Error)
	require.Len(t, groupLogs, 1)
	require.NoError(t, model.LogDB.Find(&sysLogs).Error)
	require.Len(t, sysLogs, 2)
}

func TestCleanLogAndPreMigrationCleanupHonorSplitGroupChannelRetention(t *testing.T) {
	setupSplitRetentionTestDB(t)

	t.Setenv("LOG_STORAGE_HOURS", "")
	t.Setenv("RETRY_LOG_STORAGE_HOURS", "")
	t.Setenv("LOG_DETAIL_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "")

	// System keeps 168h logs / 48h details; group channel keeps 24h logs / 6h details.
	config.SetLogStorageHours(168)
	config.SetRetryLogStorageHours(0)
	config.SetLogDetailStorageHours(48)
	config.SetGroupChannelLogStorageHours(24)
	config.SetGroupChannelLogDetailStorageHours(6)

	now := time.Now()
	aged36h := now.Add(-36 * time.Hour)
	aged12h := now.Add(-12 * time.Hour)
	aged2h := now.Add(-2 * time.Hour)

	sysLog := model.Log{
		GroupID:   "g1",
		Model:     "gpt-4o",
		RequestID: "sys-36h",
		CreatedAt: aged36h,
		RequestAt: aged36h,
	}
	require.NoError(t, model.LogDB.Create(&sysLog).Error)

	sysDetail := model.RequestDetail{
		LogID:        sysLog.ID,
		CreatedAt:    aged36h,
		ResponseBody: "sys-kept",
	}
	require.NoError(t, model.LogDB.Create(&sysDetail).Error)

	groupOldLog := model.GroupChannelLog{
		GroupID:        "fastgpt:tmb:m1",
		GroupChannelID: 1,
		Model:          "gpt-4o",
		RequestID:      "gc-36h",
		CreatedAt:      aged36h,
		RequestAt:      aged36h,
	}
	groupMidLog := model.GroupChannelLog{
		GroupID:        "fastgpt:tmb:m1",
		GroupChannelID: 1,
		Model:          "gpt-4o",
		RequestID:      "gc-12h",
		CreatedAt:      aged12h,
		RequestAt:      aged12h,
	}
	groupNewLog := model.GroupChannelLog{
		GroupID:        "fastgpt:tmb:m1",
		GroupChannelID: 1,
		Model:          "gpt-4o",
		RequestID:      "gc-2h",
		CreatedAt:      aged2h,
		RequestAt:      aged2h,
	}

	require.NoError(t, model.LogDB.Create(&groupOldLog).Error)
	require.NoError(t, model.LogDB.Create(&groupMidLog).Error)
	require.NoError(t, model.LogDB.Create(&groupNewLog).Error)

	groupDetailSeeds := []model.GroupChannelRequestDetail{
		{LogID: groupOldLog.ID, CreatedAt: aged36h, ResponseBody: "drop-36h"},
		{LogID: groupMidLog.ID, CreatedAt: aged12h, ResponseBody: "drop-12h"},
		{LogID: groupNewLog.ID, CreatedAt: aged2h, ResponseBody: "keep-2h"},
	}
	require.NoError(t, model.LogDB.Create(&groupDetailSeeds).Error)

	retrySeeds := []model.RetryLog{
		{CreatedAt: aged36h, Model: "sys-retry-kept"},
	}
	require.NoError(t, model.LogDB.Create(&retrySeeds).Error)

	groupRetrySeeds := []model.GroupChannelRetryLog{
		{CreatedAt: aged36h, GroupID: "fastgpt:tmb:m1", Model: "gc-retry-drop"},
		{CreatedAt: aged12h, GroupID: "fastgpt:tmb:m1", Model: "gc-retry-keep"},
	}
	require.NoError(t, model.LogDB.Create(&groupRetrySeeds).Error)

	require.NoError(t, model.CleanLog(100, false))

	var sysCount int64
	require.NoError(t, model.LogDB.Model(&model.Log{}).Count(&sysCount).Error)
	require.Equal(t, int64(1), sysCount)

	var sysDetailCount int64
	require.NoError(t, model.LogDB.Model(&model.RequestDetail{}).Count(&sysDetailCount).Error)
	require.Equal(t, int64(1), sysDetailCount)

	var remainingGroupLogIDs []string

	err := model.LogDB.
		Model(&model.GroupChannelLog{}).
		Order("request_id asc").
		Pluck("request_id", &remainingGroupLogIDs).
		Error
	require.NoError(t, err)
	require.Equal(t, []string{"gc-12h", "gc-2h"}, remainingGroupLogIDs)

	var remainingGroupDetails []model.GroupChannelRequestDetail
	require.NoError(t, model.LogDB.Find(&remainingGroupDetails).Error)
	require.Len(t, remainingGroupDetails, 1)
	require.Equal(t, "keep-2h", remainingGroupDetails[0].ResponseBody)

	var remainingRetry []model.RetryLog
	require.NoError(t, model.LogDB.Find(&remainingRetry).Error)
	require.Len(t, remainingRetry, 1)

	var remainingGroupRetry []model.GroupChannelRetryLog
	require.NoError(t, model.LogDB.Find(&remainingGroupRetry).Error)
	require.Len(t, remainingGroupRetry, 1)
	require.Equal(t, "gc-retry-keep", remainingGroupRetry[0].Model)

	// GroupChannelLogDetailStorageHours=-1 purges group details in preMigrationCleanup
	// while leaving system request details intact.
	config.SetGroupChannelLogDetailStorageHours(-1)
	require.NoError(t, model.PreMigrationCleanupForTest(100))

	require.NoError(t, model.LogDB.Find(&remainingGroupDetails).Error)
	require.Empty(t, remainingGroupDetails)
	require.NoError(t, model.LogDB.Model(&model.RequestDetail{}).Count(&sysDetailCount).Error)
	require.Equal(t, int64(1), sysDetailCount)
}

func TestGroupChannelLogRetentionOptionsPersistAndUpdate(t *testing.T) {
	setupSplitRetentionTestDB(t)

	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "")

	require.NoError(t, model.InitOption2DB())
	require.NoError(t, model.UpdateOption("GroupChannelLogStorageHours", "72"))
	require.NoError(t, model.UpdateOption("GroupChannelLogDetailStorageHours", "-1"))

	require.Equal(t, int64(72), config.GetGroupChannelLogStorageHours())
	require.Equal(t, int64(-1), config.GetGroupChannelLogDetailStorageHours())

	optLog, err := model.GetOption("GroupChannelLogStorageHours")
	require.NoError(t, err)
	require.Equal(t, "72", optLog.Value)

	optDetail, err := model.GetOption("GroupChannelLogDetailStorageHours")
	require.NoError(t, err)
	require.Equal(t, "-1", optDetail.Value)
}
