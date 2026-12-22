package config_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestAdminAPIAllowed(t *testing.T) {
	// The environment is read again at the end, once the setting is gone.
	t.Cleanup(config.ReloadEnv)

	for _, tc := range []struct {
		name    string
		setting string
		allowed map[string]bool
		invalid []string
	}{
		{
			name:    "unset, every address may",
			setting: "",
			allowed: map[string]bool{"203.0.113.5": true, "127.0.0.1": true, "::1": true},
		},
		{
			name:    "addresses and ranges",
			setting: " 127.0.0.1 , 10.0.0.0/8,2001:db8::/32,",
			allowed: map[string]bool{
				"127.0.0.1":   true,
				"10.1.2.3":    true,
				"2001:db8::1": true,
				// An IPv4 address may arrive in its IPv6 form.
				"::ffff:10.1.2.3": true,
				"192.168.1.1":     false,
				"::1":             false,
				"2001:db9::1":     false,
			},
		},
		{
			// An entry that is not an address is left out, and reported.
			name:    "an entry that is not an address",
			setting: "10.0.0.0/8, 192.168.1.1;",
			allowed: map[string]bool{"10.1.2.3": true, "192.168.1.1": false},
			invalid: []string{"192.168.1.1;"},
		},
		{
			// Nothing valid is left: no address is allowed, rather than all.
			name:    "entries that are not addresses only",
			setting: "10.0.0.1; 192.168.1.1",
			allowed: map[string]bool{"10.0.0.1": false, "192.168.1.1": false},
			invalid: []string{"10.0.0.1; 192.168.1.1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ADMIN_API_ALLOWED_IPS", tc.setting)
			config.ReloadEnv()

			for ip, want := range tc.allowed {
				require.Equal(t, want, config.AdminAPIAllowed(ip), ip)
			}

			require.Equal(t, tc.invalid, config.InvalidAdminAPIAllowedIPs)
		})
	}
}
