package config_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestGroupChannelLogRetentionInheritanceAndEnvOverride(t *testing.T) {
	t.Setenv("LOG_STORAGE_HOURS", "")
	t.Setenv("LOG_DETAIL_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "")

	oldLog := config.GetLogStorageHours()
	oldDetail := config.GetLogDetailStorageHours()
	oldGroupLog := config.GetGroupChannelLogStorageHours()
	oldGroupDetail := config.GetGroupChannelLogDetailStorageHours()
	t.Cleanup(func() {
		config.SetLogStorageHours(oldLog)
		config.SetLogDetailStorageHours(oldDetail)
		config.SetGroupChannelLogStorageHours(oldGroupLog)
		config.SetGroupChannelLogDetailStorageHours(oldGroupDetail)
	})

	// 0 inherits global values.
	config.SetLogStorageHours(168)
	config.SetLogDetailStorageHours(24)
	config.SetGroupChannelLogStorageHours(0)
	config.SetGroupChannelLogDetailStorageHours(0)

	require.Equal(t, int64(168), config.GetEffectiveGroupChannelLogStorageHours())
	require.Equal(t, int64(24), config.GetEffectiveGroupChannelLogDetailStorageHours())

	// Explicit non-zero overrides global values independently.
	config.SetGroupChannelLogStorageHours(72)
	config.SetGroupChannelLogDetailStorageHours(-1)

	require.Equal(t, int64(168), config.GetLogStorageHours())
	require.Equal(t, int64(24), config.GetLogDetailStorageHours())
	require.Equal(t, int64(72), config.GetEffectiveGroupChannelLogStorageHours())
	require.Equal(t, int64(-1), config.GetEffectiveGroupChannelLogDetailStorageHours())

	// Environment variables override setter arguments and ReloadEnv applies them on boot.
	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "48")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "-1")
	config.SetGroupChannelLogStorageHours(100)
	config.SetGroupChannelLogDetailStorageHours(12)
	require.Equal(t, int64(48), config.GetGroupChannelLogStorageHours())
	require.Equal(t, int64(-1), config.GetGroupChannelLogDetailStorageHours())

	t.Setenv("GROUP_CHANNEL_LOG_STORAGE_HOURS", "36")
	t.Setenv("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", "6")
	config.ReloadEnv()
	require.Equal(t, int64(36), config.GetGroupChannelLogStorageHours())
	require.Equal(t, int64(6), config.GetGroupChannelLogDetailStorageHours())
}
