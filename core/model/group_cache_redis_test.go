//nolint:testpackage
package model

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// TestGroupCacheUpdateUncachedDoesNotCreatePartialEntry guards the redis
// scripts behind CacheUpdateGroupStatus, CacheUpdateGroupRPMRatio, and
// CacheUpdateGroupTPMRatio. In Lua, 0 is truthy, so `if redis.call("HExists", ...)`
// used to write a partial hash with no TTL when the group was not cached,
// causing CacheGetGroup to treat Status != 0 as a valid cache hit with zeroed
// fields.
func TestGroupCacheUpdateUncachedDoesNotCreatePartialEntry(t *testing.T) {
	withTestTokenCacheRedisEnv(t, func(ctx context.Context, client *redis.Client) {
		require.NoError(t, DB.AutoMigrate(&Group{}, &GroupModelConfig{}))

		group := &Group{
			ID:         "uncached-group-status",
			Status:     GroupStatusEnabled,
			UsedAmount: 12.5,
			RPMRatio:   2.5,
			TPMRatio:   3.5,
		}
		require.NoError(t, DB.Create(group).Error)

		cacheKey := getGroupCacheKey(group.ID)

		require.NoError(t, CacheUpdateGroupStatus(group.ID, GroupStatusDisabled))

		exists, err := client.Exists(ctx, cacheKey).Result()
		require.NoError(t, err)
		require.Equal(t, int64(0), exists, "CacheUpdateGroupStatus must not create a partial hash for an uncached group")

		require.NoError(t, CacheUpdateGroupRPMRatio(group.ID, 5.0))

		exists, err = client.Exists(ctx, cacheKey).Result()
		require.NoError(t, err)
		require.Equal(t, int64(0), exists, "CacheUpdateGroupRPMRatio must not create a partial hash for an uncached group")

		require.NoError(t, CacheUpdateGroupTPMRatio(group.ID, 6.0))

		exists, err = client.Exists(ctx, cacheKey).Result()
		require.NoError(t, err)
		require.Equal(t, int64(0), exists, "CacheUpdateGroupTPMRatio must not create a partial hash for an uncached group")

		got, err := CacheGetGroup(group.ID)
		require.NoError(t, err)
		require.Equal(t, group.Status, got.Status)
		require.InDelta(t, group.UsedAmount, got.UsedAmount, 1e-12)
		require.InDelta(t, group.RPMRatio, got.RPMRatio, 1e-12)
		require.InDelta(t, group.TPMRatio, got.TPMRatio, 1e-12)
	})
}

// TestGroupCacheUpdateCachedFields verifies that CacheUpdateGroupStatus,
// CacheUpdateGroupRPMRatio, and CacheUpdateGroupTPMRatio still update the
// corresponding hash fields when the group is already cached in Redis.
func TestGroupCacheUpdateCachedFields(t *testing.T) {
	withTestTokenCacheRedisEnv(t, func(ctx context.Context, client *redis.Client) {
		groupID := "cached-group-update"
		cacheKey := getGroupCacheKey(groupID)

		require.NoError(t, CacheSetGroup(&GroupCache{
			ID:       groupID,
			Status:   GroupStatusEnabled,
			RPMRatio: 1.0,
			TPMRatio: 1.0,
		}))

		require.NoError(t, CacheUpdateGroupStatus(groupID, GroupStatusDisabled))
		require.NoError(t, CacheUpdateGroupRPMRatio(groupID, 2.5))
		require.NoError(t, CacheUpdateGroupTPMRatio(groupID, 3.5))

		st, err := client.HGet(ctx, cacheKey, "st").Int()
		require.NoError(t, err)
		require.Equal(t, GroupStatusDisabled, st)

		rpm, err := client.HGet(ctx, cacheKey, "rpm_r").Float64()
		require.NoError(t, err)
		require.InDelta(t, 2.5, rpm, 1e-12)

		tpm, err := client.HGet(ctx, cacheKey, "tpm_r").Float64()
		require.NoError(t, err)
		require.InDelta(t, 3.5, tpm, 1e-12)
	})
}
