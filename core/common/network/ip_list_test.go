package network_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/network"
	"github.com/stretchr/testify/require"
)

func TestIsIPListEntry(t *testing.T) {
	for _, entry := range []string{
		"203.0.113.7",
		"2001:db8::1",
		"198.51.100.0/24",
		"2001:db8::/32",
	} {
		require.True(t, network.IsIPListEntry(entry), entry)
	}

	for _, entry := range []string{"", "203.0.113.7/33", "10.0.0.*", "example.com"} {
		require.False(t, network.IsIPListEntry(entry), entry)
	}
}

func TestIPListContains(t *testing.T) {
	list := network.ParseIPList([]string{
		"203.0.113.7",
		"::ffff:203.0.113.8",
		"198.51.100.0/24",
		"2001:db8::/32",
		"2001:db9:0:0:0:0:0:1",
		// Neither an address nor a range: it is left out.
		"10.0.0.*",
		"",
	})

	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{ip: "203.0.113.7", want: true},
		{ip: "203.0.113.8", want: true},
		{ip: "203.0.113.9"},
		{ip: "198.51.100.255", want: true},
		{ip: "198.51.101.1"},
		{ip: "2001:db8::1", want: true},
		// The listed address written the short way.
		{ip: "2001:db9::1", want: true},
		{ip: "2001:db9::2"},
		// An IPv4 address the proxy may report in its IPv6 form.
		{ip: "::ffff:198.51.100.9", want: true},
		{ip: "::ffff:203.0.113.7", want: true},
		{ip: "10.0.0.1"},
		{ip: "not an address"},
		{ip: ""},
	} {
		require.Equal(t, tc.want, list.Contains(tc.ip), tc.ip)
	}
}

func TestEmptyIPListContainsNothing(t *testing.T) {
	var missing *network.IPList

	require.False(t, missing.Contains("203.0.113.7"))
	require.False(t, network.ParseIPList(nil).Contains("203.0.113.7"))
	require.False(t, network.ParseIPList([]string{"10.0.0.*"}).Contains("10.0.0.1"))
}
