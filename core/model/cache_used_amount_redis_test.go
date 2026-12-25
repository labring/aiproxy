//nolint:testpackage
package model

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// TestTokenUsedAmountRedisOnlyIncrease guards the redis script behind
// CacheUpdateTokenUsedAmountOnlyIncrease: it used to read and write the hash
// field "ua" while TokenCache stores used_amount under "u", so the cached
// used_amount never advanced, and it compared the amounts as strings.
func TestTokenUsedAmountRedisOnlyIncrease(t *testing.T) {
	withTestTokenCacheRedisEnv(t, func(ctx context.Context, client *redis.Client) {
		keyHash := HashTokenKey("sk-token-used-amount-only-increase")
		cacheKey := getTokenCacheKey(keyHash)

		require.NoError(t, CacheSetToken(&TokenCache{
			ID:      1,
			Group:   "used-amount-group",
			KeyHash: keyHash,
			Name:    "used-amount",
			Status:  TokenStatusEnabled,
			Quota:   100,
		}))

		requireUsedAmount := func(field string, want float64, msg string) {
			t.Helper()

			got, err := client.HGet(ctx, cacheKey, field).Float64()
			require.NoError(t, err)
			require.InDelta(t, want, got, 1e-12, msg)
		}

		require.NoError(t, CacheUpdateTokenUsedAmountOnlyIncrease(keyHash, 0.00017))
		require.NoError(t, CacheUpdateTokenUsedAmountOnlyIncrease(keyHash, 0.00051))
		requireUsedAmount("u", 0.00051, "used_amount must be written to field u")

		exists, err := client.HExists(ctx, cacheKey, "ua").Result()
		require.NoError(t, err)
		require.False(t, exists, "token cache has no field ua")

		// "10" < "2" as strings, so a string comparison keeps 2.
		require.NoError(t, CacheUpdateTokenUsedAmountOnlyIncrease(keyHash, 2))
		require.NoError(t, CacheUpdateTokenUsedAmountOnlyIncrease(keyHash, 10))
		requireUsedAmount("u", 10, "10 must replace 2")

		require.NoError(t, CacheUpdateTokenUsedAmountOnlyIncrease(keyHash, 5))
		requireUsedAmount("u", 10, "5 must not replace 10")
	})
}

// TestTokenQuotaRedisExhaustedAfterLocalCacheExpiry checks that a token over
// its quota is rejected once the local cache expires and the token is read
// back from redis.
func TestTokenQuotaRedisExhaustedAfterLocalCacheExpiry(t *testing.T) {
	withTestTokenCacheRedisEnv(t, func(_ context.Context, _ *redis.Client) {
		key := GenerateTokenKey()
		token := &Token{
			Name:    "quota-exhausted",
			GroupID: "quota-group",
			KeyHash: HashTokenKey(key),
			Status:  TokenStatusEnabled,
			Quota:   0.0001,
		}
		require.NoError(t, DB.Create(token).Error)
		require.NoError(t, CacheSetToken(token.ToTokenCache()))

		require.NoError(t, UpdateTokenUsedAmount(token.ID, 0.00017, 1))

		modelLocalCache.Flush()

		_, err := GetAndValidateToken(key)
		require.ErrorContains(t, err, "total quota is exhausted")
	})
}

// TestGroupUsedAmountRedisOnlyIncrease guards the numeric comparison in the
// redis script behind CacheUpdateGroupUsedAmountOnlyIncrease.
func TestGroupUsedAmountRedisOnlyIncrease(t *testing.T) {
	withTestTokenCacheRedisEnv(t, func(ctx context.Context, client *redis.Client) {
		groupID := "group-used-amount-only-increase"
		cacheKey := getGroupCacheKey(groupID)

		require.NoError(t, CacheSetGroup(&GroupCache{
			ID:     groupID,
			Status: GroupStatusEnabled,
		}))

		requireUsedAmount := func(want float64, msg string) {
			t.Helper()

			got, err := client.HGet(ctx, cacheKey, "ua").Float64()
			require.NoError(t, err)
			require.InDelta(t, want, got, 1e-12, msg)
		}

		require.NoError(t, CacheUpdateGroupUsedAmountOnlyIncrease(groupID, 2))
		require.NoError(t, CacheUpdateGroupUsedAmountOnlyIncrease(groupID, 10))
		requireUsedAmount(10, "10 must replace 2")

		require.NoError(t, CacheUpdateGroupUsedAmountOnlyIncrease(groupID, 5))
		requireUsedAmount(10, "5 must not replace 10")
	})
}
