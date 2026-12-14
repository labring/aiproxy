package config_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestIPBlacklistEnvironmentOverride(t *testing.T) {
	oldBlacklist := config.GetIPBlacklist()
	t.Cleanup(func() { config.SetIPBlacklist(oldBlacklist) })

	t.Setenv("IP_BLACKLIST", "")
	config.SetIPBlacklist([]string{"203.0.113.7"})
	require.Equal(t, []string{"203.0.113.7"}, config.GetIPBlacklist())
	require.True(t, config.GetIPBlockList().Contains("203.0.113.7"))

	// The list the requests are checked against follows the option.
	t.Setenv("IP_BLACKLIST", `["198.51.100.0/24"]`)
	config.SetIPBlacklist([]string{"203.0.113.7"})
	require.Equal(t, []string{"198.51.100.0/24"}, config.GetIPBlacklist())
	require.False(t, config.GetIPBlockList().Contains("203.0.113.7"))
	require.True(t, config.GetIPBlockList().Contains("198.51.100.7"))
}
