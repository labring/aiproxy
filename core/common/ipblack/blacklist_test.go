package ipblack_test

import (
	"context"
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/ipblack"
	"github.com/stretchr/testify/require"
)

func TestGetIPIsBlockAnyWayBlocksBlacklistedAddresses(t *testing.T) {
	oldBlacklist := config.GetIPBlacklist()
	t.Cleanup(func() { config.SetIPBlacklist(oldBlacklist) })

	config.SetIPBlacklist([]string{"203.0.113.7", "198.51.100.0/24"})

	ctx := context.Background()

	for _, ip := range []string{
		"203.0.113.7",
		"198.51.100.9",
		"::ffff:198.51.100.9",
	} {
		require.True(t, ipblack.GetIPIsBlockAnyWay(ctx, ip), ip)
	}

	for _, ip := range []string{"203.0.113.8", "198.51.101.1", "2001:db8::1"} {
		require.False(t, ipblack.GetIPIsBlockAnyWay(ctx, ip), ip)
	}
}
