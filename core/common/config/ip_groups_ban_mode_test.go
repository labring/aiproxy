package config_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/stretchr/testify/require"
)

func TestIPGroupsBanMode(t *testing.T) {
	// A value that was never set, or one that is not known, keeps the groups
	// as what a ban disables.
	require.Equal(t, config.BanModeGroup, config.GetIPGroupsBanMode())

	t.Cleanup(func() { config.SetIPGroupsBanMode("") })

	for _, tt := range []struct {
		env, value, want string
	}{
		{value: "token", want: config.BanModeToken},
		{value: " Token ", want: config.BanModeToken},
		{value: "group", want: config.BanModeGroup},
		{value: "tokens", want: config.BanModeGroup},
		{want: config.BanModeGroup},
		{env: "token", value: "group", want: config.BanModeToken},
		{env: "nope", value: "token", want: config.BanModeGroup},
	} {
		t.Run(tt.env+"/"+tt.value, func(t *testing.T) {
			t.Setenv("IP_GROUPS_BAN_MODE", tt.env)
			config.SetIPGroupsBanMode(tt.value)
			require.Equal(t, tt.want, config.GetIPGroupsBanMode())
		})
	}
}
