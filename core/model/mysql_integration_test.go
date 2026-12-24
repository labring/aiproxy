//go:build mysql_integration

//nolint:testpackage
package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// TestMySQLIntegration uses only the disposable services started by scripts/check-mysql.sh.
func TestMySQLIntegration(t *testing.T) {
	port := os.Getenv("PROBE_SQL_PORT")

	redisPort := os.Getenv("PROBE_REDIS_PORT")
	if port == "" || redisPort == "" {
		t.Skip("use scripts/check-mysql.sh")
	}

	user := os.Getenv("PROBE_USER")
	if user == "" {
		user = "root"
	}

	database := os.Getenv("PROBE_DB")
	if database == "" {
		database = "probe"
	}

	t.Setenv(
		"SQL_DSN",
		fmt.Sprintf(
			"mysql://%s:%s@127.0.0.1:%s/%s?charset=utf8mb4",
			user,
			os.Getenv("PROBE_PASSWORD"),
			port,
			database,
		),
	)

	open := func() *gorm.DB {
		db, err := chooseDB("SQL_DSN")
		require.NoError(t, err)
		return db
	}
	oldDB, oldLog, oldRDB, enabled, sqlite := DB, LogDB, common.RDB, common.RedisEnabled, common.UsingSQLite
	DB = open()
	LogDB = DB
	common.UsingSQLite = false
	common.RDB = redis.NewClient(&redis.Options{Addr: "127.0.0.1:" + redisPort})
	common.RedisEnabled = true
	t.Cleanup(func() {
		modelLocalCache.Flush()

		redisErr, dbErr := common.RDB.Close(), CloseDB()
		DB, LogDB, common.RDB, common.RedisEnabled, common.UsingSQLite = oldDB, oldLog, oldRDB, enabled, sqlite

		require.NoError(t, redisErr)
		require.NoError(t, dbErr)
	})
	require.NoError(t, common.RDB.Ping(t.Context()).Err())

	tables, err := DB.Migrator().GetTables()
	require.NoError(t, err)
	require.Empty(t, tables, "requires an empty probe database")

	reconnect := func() {
		require.NoError(t, CloseDB())

		DB = open()
		LogDB = DB
	}
	for _, phase := range []string{"fresh", "restart"} {
		if phase == "restart" {
			reconnect()
		}

		t.Run(phase, func(t *testing.T) {
			t.Run("main", func(t *testing.T) { require.NoError(t, migrateDB()) })
			// Run log migration and the background index builders separately to observe every error.
			t.Run("logs", func(t *testing.T) { require.NoError(t, migrateLogTables(LogDB)) })

			tables, err := DB.Migrator().GetTables()
			require.NoError(t, err)
			t.Logf("%d tables", len(tables))
			require.Len(t, tables, 32)
		})
		t.Run(phase+"_indexes", func(t *testing.T) {
			for name, build := range map[string]func(*gorm.DB) error{
				"log": CreateLogIndexes, "group_channel_log": CreateGroupChannelLogIndexes,
				"hour": CreateSummaryIndexs, "minute": CreateSummaryMinuteIndexs,
				"group_hour": CreateGroupSummaryIndexs, "group_minute": CreateGroupSummaryMinuteIndexs,
				"channel_hour": CreateGroupChannelSummaryIndexs, "channel_minute": CreateGroupChannelSummaryMinuteIndexs,
				"token_hour": CreateGroupChannelTokenSummaryIndexs, "token_minute": CreateGroupChannelTokenSummaryMinuteIndexs,
			} {
				t.Run(name, func(t *testing.T) { require.NoError(t, build(LogDB)) })
			}
		})
	}

	t.Run("token", checkMySQLToken)
	t.Run("mutations", checkMySQLMutations)
	t.Run("lease", checkMySQLLease)
	t.Run("summary", checkMySQLSummary)
	t.Run("store", checkMySQLStore)
	t.Run("queries", checkMySQLQueries)
	t.Run("mixed", checkMixedDatabases)
}

func checkMySQLToken(t *testing.T) {
	group := Group{ID: "probe"}
	require.NoError(t, DB.Create(&group).Error)
	token := Token{Name: "probe", GroupID: group.ID, Scope: ChannelScopeGlobal}
	require.NoError(t, DB.Create(&token).Error)
	_, err := GetTokenByKeyForAuth(token.Key)
	require.NoError(t, err)
	cached, err := common.RDB.Exists(t.Context(), getTokenCacheKey(token.KeyHash)).Result()
	require.NoError(t, err)
	require.EqualValues(t, 1, cached)
	require.NoError(t, UpdateTokenStatus(token.ID, TokenStatusDisabled, "probe"))
	dbToken, err := GetTokenByID(token.ID)
	require.NoError(t, err)
	require.Equal(t, TokenStatusDisabled, dbToken.Status)
	t.Run("cached", func(t *testing.T) {
		// Reproduce another process retaining its pre-update local entry.
		cacheSetModelLocal(getTokenCacheKey(token.KeyHash), token.ToTokenCache(), cloneTokenCache)
		_, err := GetTokenByKeyForAuth(token.Key)
		require.ErrorContains(t, err, "disabled")
	})
	t.Run(
		"repeat",
		func(t *testing.T) { require.NoError(t, UpdateTokenStatus(token.ID, TokenStatusDisabled, "probe")) },
	)
	t.Run("delete", func(t *testing.T) {
		require.NoError(t, DeleteTokenByID(token.ID))

		var count int64
		require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.ID).Count(&count).Error)
		require.Zero(t, count)
		modelLocalCache.Flush()

		_, err := GetTokenByKeyForAuth(token.Key)
		require.ErrorContains(t, err, "invalid token")
	})
}

func checkMySQLSummary(t *testing.T) {
	const n = 32

	var g errgroup.Group
	g.SetLimit(8)

	for i := range n {
		g.Go(func() error {
			d := SummaryData{}
			d.RequestCount = 1

			d.TotalTokens = ZeroNullInt64(i + 1)
			if i%4 == 0 {
				d.RetryCount = 1
			}

			if err := UpsertSummaryMinute(
				SummaryMinuteUnique{ChannelID: 1, Model: "probe", MinuteTimestamp: 3600},
				d,
			); err != nil {
				return err
			}

			return UpsertSummary(
				SummaryUnique{ChannelID: 1, Model: "probe", HourTimestamp: 3600},
				d,
			)
		})
	}

	require.NoError(t, g.Wait())

	for _, model := range []any{&Summary{}, &SummaryMinute{}} {
		var rows []struct{ RequestCount, RetryCount, TotalTokens int64 }
		require.NoError(
			t,
			LogDB.Model(model).Select("request_count,retry_count,total_tokens").Find(&rows).Error,
		)
		require.Len(t, rows, 1)
		t.Logf("%T %+v", model, rows[0])
		require.EqualValues(t, n, rows[0].RequestCount)
		require.EqualValues(t, n/4, rows[0].RetryCount)
		require.EqualValues(t, n*(n+1)/2, rows[0].TotalTokens)
	}

	fields := SummarySelectFields{"request_count", "retry_count", "total_tokens"}
	hours, err := getChartData(time.Time{}, time.Time{}, 1, "probe", TimeSpanHour, time.UTC, fields)
	require.NoError(t, err)
	minutes, err := getChartDataMinute(
		time.Time{},
		time.Time{},
		1,
		"probe",
		TimeSpanMinute,
		time.UTC,
		fields,
	)
	require.NoError(t, err)

	for _, chart := range [][]ChartData{hours, minutes} {
		require.Len(t, chart, 1)
		require.EqualValues(t, n, chart[0].RequestCount)
		require.EqualValues(t, n/4, chart[0].RetryCount)
		require.EqualValues(t, n*(n+1)/2, chart[0].TotalTokens)
	}
}

func checkMySQLStore(t *testing.T) {
	t.Run("concurrent", func(t *testing.T) {
		var g errgroup.Group

		id := common.ShortUUID()

		winners := make(chan int, 8)
		for i := range 8 {
			g.Go(func() error {
				s, err := SaveIfNotExistStoreByScope(
					&StoreV2{ID: id, GroupID: "probe", TokenID: 1, ChannelID: i + 1},
					ChannelScopeGroup,
				)
				if err != nil {
					return err
				}

				winners <- s.ChannelID

				return nil
			})
		}

		require.NoError(t, g.Wait())
		close(winners)

		row, err := GetStoreByScope("probe", 1, id, ChannelScopeGroup)
		require.NoError(t, err)

		for winner := range winners {
			require.Equal(t, row.ChannelID, winner)
		}
	})

	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired_%t", expired), func(t *testing.T) {
			s := StoreV2{ID: t.Name(), GroupID: "probe", TokenID: 1, ChannelID: 1}
			if expired {
				s.ExpiresAt = time.Now().Add(-time.Hour)
			}

			require.NoError(t, LogDB.Create(&s).Error)
			next := &StoreV2{ID: s.ID, GroupID: s.GroupID, TokenID: s.TokenID, ChannelID: 2}
			saved, err := SaveStoreWithOption(next, SaveStoreOption{MinUpdateInterval: time.Hour})
			require.NoError(t, err)

			want := 1
			if expired {
				want = 2
			}

			require.Equal(t, want, saved.ChannelID)
		})
	}
}

func checkMySQLQueries(t *testing.T) {
	t.Run("options", func(t *testing.T) {
		oldKeys := optionKeys
		t.Cleanup(func() { optionKeys = oldKeys })

		optionKeys = []string{"LogStorageHours"}
		require.NoError(t, saveOption(optionKeys[0], "12"))

		options, err := GetAllOption()
		require.NoError(t, err)
		require.Len(t, options, 1)
		require.Equal(t, "12", options[0].Value)
	})
	t.Run("search", func(t *testing.T) {
		_, total, err := SearchGroup("PROBE", 1, 10, "", 0)
		require.NoError(t, err)
		require.Positive(t, total)
	})
	t.Run("ip_groups", func(t *testing.T) {
		for _, group := range []string{"A,B", "B", "B"} {
			require.NoError(
				t,
				LogDB.Create(
					&Log{
						IP:        "192.0.2.1",
						GroupID:   group,
						Model:     "probe",
						CreatedAt: time.Now().Add(-time.Hour),
					},
				).Error,
			)
		}

		groups, err := GetIPGroups(2, time.Time{}, time.Time{})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"A,B", "B"}, groups["192.0.2.1"])
		groups, err = GetIPGroups(3, time.Time{}, time.Now())
		require.NoError(t, err)
		require.Empty(t, groups)
		require.NoError(t, cleanLogTable[Log](time.Now(), 1))

		var count int64
		require.NoError(t, LogDB.Model(&Log{}).Count(&count).Error)
		require.EqualValues(t, 2, count)
	})
	t.Run("maintenance", func(t *testing.T) { require.NoError(t, optimizeLog()) })
	t.Run("large_detail", func(t *testing.T) {
		row := Log{
			Model:         "probe",
			RequestDetail: &RequestDetail{RequestBody: strings.Repeat("x", 131072)},
		}
		require.NoError(t, LogDB.Create(&row).Error)

		var loaded RequestDetail
		require.NoError(t, LogDB.Where("log_id = ?", row.ID).First(&loaded).Error)
		require.Equal(t, len(row.RequestDetail.RequestBody), len(loaded.RequestBody))
	})
}

func checkMySQLMutations(t *testing.T) {
	group := Group{ID: "existing"}
	require.NoError(t, DB.Create(&group).Error)
	token := Token{Name: "backfill", GroupID: group.ID}
	require.NoError(t, DB.Create(&token).Error)
	require.NoError(t, DB.Model(&token).UpdateColumn("key_hash", "").Error)
	require.NoError(t, migrateTokenKeyHash())

	current, err := GetTokenByID(token.ID)
	require.NoError(t, err)
	require.Equal(t, HashTokenKey(token.Key), current.KeyHash)
	require.NoError(t, UpdateGroupTokenName(group.ID, token.ID, "changed"))
	require.NoError(t, UpdateTokenUsedAmount(token.ID, 2.5, 1))
	require.NoError(t, UpdateGroupUsedAmountAndRequestCount(group.ID, 2.5, 1))
	updated, err := UpdateGroupToken(token.ID, group.ID, UpdateTokenRequest{Quota: new(10.0)})
	require.NoError(t, err)
	require.Equal(t, "changed", string(updated.Name))
	require.InDelta(t, 2.5, updated.UsedAmount, 0.001)
	require.Equal(t, 1, updated.RequestCount)

	rotated, key, err := RotateGroupToken(group.ID, token.ID, TokenRotateModeHash, nil)
	require.NoError(t, err)
	require.Empty(t, rotated.Key)
	require.Equal(t, HashTokenKey(key), rotated.KeyHash)
	_, err = GetTokenByKeyForAuth(key)
	require.NoError(t, err)
	require.NoError(t, DeleteGroupTokensByIDs("other", []int{token.ID}))
	_, err = GetTokenByID(token.ID)
	require.NoError(t, err)
	require.NoError(t, DeleteGroupTokensByIDs(group.ID, []int{token.ID}))
	modelLocalCache.Flush()

	_, err = GetTokenByKeyForAuth(key)
	require.ErrorContains(t, err, "invalid token")

	channel := Channel{Name: "before", Key: "test", Type: 1}
	require.NoError(t, DB.Create(&channel).Error)

	patch := ChannelPatch{Name: new("after")}
	require.NoError(t, UpdateChannel(&Channel{ID: channel.ID}, &patch))

	channels, _, err := SearchChannels("AFTER", 1, 10, ChannelFilter{Key: "test"}, "")
	require.NoError(t, err)
	require.Len(t, channels, 1)
}

func checkMySQLLease(t *testing.T) {
	now := time.Now()
	info := AsyncUsageInfo{RequestID: "lease", NextPollAt: now.Add(-time.Minute)}
	require.NoError(t, LogDB.Create(&info).Error)

	var (
		wins    atomic.Int32
		workers errgroup.Group
	)
	for i := range 8 {
		workers.Go(func() error {
			claimed, err := TryClaimAsyncUsageInfo(
				&AsyncUsageInfo{ID: info.ID},
				fmt.Sprintf("worker-%d", i),
				now.Add(time.Minute),
				now,
			)
			if claimed {
				wins.Add(1)
			}

			return err
		})
	}

	require.NoError(t, workers.Wait())
	require.EqualValues(t, 1, wins.Load())
	require.NoError(t, LogDB.First(&info, info.ID).Error)
	next := AsyncUsageInfo{ID: info.ID}
	claimed, err := TryClaimAsyncUsageInfo(
		&next,
		"new",
		now.Add(3*time.Minute),
		now.Add(2*time.Minute),
	)
	require.NoError(t, err)
	require.True(t, claimed)

	saved, err := SaveClaimedAsyncUsageResult(
		&info,
		Usage{TotalTokens: 1},
		UsageContext{},
		Amount{},
	)
	require.NoError(t, err)
	require.False(t, saved)
	saved, err = SaveClaimedAsyncUsageResult(&next, Usage{TotalTokens: 2}, UsageContext{}, Amount{})
	require.NoError(t, err)
	require.True(t, saved)
}

func checkMixedDatabases(t *testing.T) {
	primary, logs := DB, LogDB
	sqlite, err := OpenSQLite(filepath.Join(t.TempDir(), "mixed.db"))
	require.NoError(t, err)
	t.Cleanup(func() {
		DB, LogDB = primary, logs

		require.NoError(t, closeDB(sqlite))
	})
	require.NoError(t, sqlite.AutoMigrate(&Group{}, &Log{}))
	DB = sqlite
	_, _, err = SearchGroup("mixed", 1, 10, "", 0)
	require.NoError(t, err)
	require.NoError(t, optimizeLog())

	DB, LogDB = primary, sqlite
	_, _, err = SearchGroup("PROBE", 1, 10, "", 0)
	require.NoError(t, err)
	require.NoError(t, optimizeLog())
}
