package config_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestIPGroupsWhitelistEnvironmentOverride(t *testing.T) {
	oldWhitelist := config.GetIPGroupsWhitelist()
	t.Cleanup(func() { config.SetIPGroupsWhitelist(oldWhitelist) })

	t.Setenv("IP_GROUPS_WHITELIST", "")
	config.SetIPGroupsWhitelist([]string{"203.0.113.7", "198.51.100.0/24"})
	require.Equal(t, []string{"203.0.113.7", "198.51.100.0/24"}, config.GetIPGroupsWhitelist())

	t.Setenv("IP_GROUPS_WHITELIST", `["198.51.100.0/24"]`)
	config.SetIPGroupsWhitelist([]string{"203.0.113.7"})
	require.Equal(t, []string{"198.51.100.0/24"}, config.GetIPGroupsWhitelist())
}
