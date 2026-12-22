package config

import (
	"os"
	"strings"

	"github.com/labring/aiproxy/core/common/env"
)

var (
	DebugEnabled                       bool
	DebugSQLEnabled                    bool
	DisableAutoMigrateDB               bool
	AdminKey                           string
	WebPath                            string
	DisableWeb                         bool
	DisableWebRoot                     bool
	FfmpegEnabled                      bool
	InternalToken                      string
	DisableModelConfig                 bool
	EnableAdminBypassChannelModelCheck bool
	Redis                              string
	RedisKeyPrefix                     string
	ConfigFilePath                     string

	// TrustedProxies is a comma-separated list of CIDRs the reverse proxy
	// (e.g. Higress) connects from; X-Forwarded-For is only honored for them.
	// Unset means loopback/private ranges only; "*" restores the trust-all
	// default.
	TrustedProxies string
	// GatewaySecret, when set, must be sent by the gateway in the
	// X-Gateway-Secret header for its forwarding headers to be trusted.
	GatewaySecret string

	// AdminAPIAllowedIPs is a comma-separated list of the IP addresses and
	// CIDR ranges the admin API may be called from. Unset, every address may.
	// The address is the one of the IP blacklist: behind a reverse proxy, the
	// proxies of TRUSTED_PROXIES tell whose X-Forwarded-For it is.
	AdminAPIAllowedIPs string
	// InvalidAdminAPIAllowedIPs are the entries of AdminAPIAllowedIPs that are
	// neither an IP address nor a CIDR range. They are left out of the list.
	InvalidAdminAPIAllowedIPs []string

	// MaskChannelKeys replaces channel keys with a preview in every API
	// response when set.
	MaskChannelKeys bool

	// OnCall Lark configuration for urgent alerts
	OnCallLarkAppID     string
	OnCallLarkAppSecret string
	OnCallLarkOpenIDs   []string // comma-separated open IDs
)

func ReloadEnv() {
	reloadLimits()
	SetRetryBudget(GetRetryBudget())
	SetLogStorageHours(GetLogStorageHours())
	SetRetryLogStorageHours(GetRetryLogStorageHours())
	SetLogDetailStorageHours(GetLogDetailStorageHours())
	SetGroupChannelLogStorageHours(GetGroupChannelLogStorageHours())
	SetGroupChannelLogDetailStorageHours(GetGroupChannelLogDetailStorageHours())

	DebugEnabled = env.Bool("DEBUG", false)
	DebugSQLEnabled = env.Bool("DEBUG_SQL", false)
	DisableAutoMigrateDB = env.Bool("DISABLE_AUTO_MIGRATE_DB", false)
	AdminKey = os.Getenv("ADMIN_KEY")
	WebPath = os.Getenv("WEB_PATH")
	DisableWeb = env.Bool("DISABLE_WEB", false)
	DisableWebRoot = env.Bool("DISABLE_WEB_ROOT", false)
	FfmpegEnabled = env.Bool("FFMPEG_ENABLED", false)
	InternalToken = os.Getenv("INTERNAL_TOKEN")
	DisableModelConfig = env.Bool("DISABLE_MODEL_CONFIG", false)
	EnableAdminBypassChannelModelCheck = env.Bool("ENABLE_ADMIN_BYPASS_CHANNEL_MODEL_CHECK", false)
	Redis = env.String("REDIS", os.Getenv("REDIS_CONN_STRING"))
	RedisKeyPrefix = os.Getenv("REDIS_KEY_PREFIX")
	ConfigFilePath = env.String("CONFIG_FILE_PATH", "./config.yaml")
	TrustedProxies = os.Getenv("TRUSTED_PROXIES")
	GatewaySecret = os.Getenv("GATEWAY_SECRET")
	AdminAPIAllowedIPs = os.Getenv("ADMIN_API_ALLOWED_IPS")
	InvalidAdminAPIAllowedIPs = setAdminAPIAllowlist(AdminAPIAllowedIPs)
	MaskChannelKeys = env.Bool("MASK_CHANNEL_KEYS", false)

	// OnCall Lark configuration
	OnCallLarkAppID = os.Getenv("ON_CALL_LARK_APP_ID")
	OnCallLarkAppSecret = os.Getenv("ON_CALL_LARK_APP_SECRET")
	OnCallLarkOpenIDs = parseOpenIDs(os.Getenv("ON_CALL_LARK_OPEN_ID"))
}

// parseOpenIDs parses comma-separated open IDs
func parseOpenIDs(s string) []string {
	if s == "" {
		return nil
	}

	parts := strings.Split(s, ",")

	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}

	return result
}

func init() {
	ReloadEnv()
}
