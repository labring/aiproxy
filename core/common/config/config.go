package config

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/labring/aiproxy/core/common/env"
	"github.com/labring/aiproxy/core/common/network"
)

const MaxRetryBudgetSeconds = 180

// What the IP groups check bans once an IP uses enough groups.
const (
	// BanModeGroup disables the groups the IP uses.
	BanModeGroup = "group"
	// BanModeToken disables the tokens of those groups instead.
	BanModeToken = "token"
)

var (
	disableServe                      atomic.Bool
	logStorageHours                   atomic.Int64 // default 0 means no limit
	retryLogStorageHours              atomic.Int64 // default 0 means no limit
	groupChannelLogStorageHours       atomic.Int64 // default 0 means inherit logStorageHours
	groupChannelLogDetailStorageHours atomic.Int64 // default 0 means inherit logDetailStorageHours
	saveAllLogDetail                  atomic.Bool
	preciseTokenCount                 atomic.Bool
	logDetailRequestBodyMaxSize       int64 = 8 * 1024 // 8KB
	logDetailResponseBodyMaxSize      int64 = 8 * 1024 // 8KB
	logDetailStorageHours             int64 = 3 * 24   // 3 days
	cleanLogBatchSize                 int64 = 10000
	notifyNote                        atomic.Value
	ipGroupsThreshold                 atomic.Int64
	ipGroupsBanThreshold              atomic.Int64
	ipGroupsBanMode                   atomic.Value
	ipGroupsWhitelist                 atomic.Value
	ipBlacklist                       atomic.Value
	ipBlockList                       atomic.Pointer[network.IPList]
	adminAPIAllowlist                 atomic.Pointer[network.IPList]
	retryTimes                        atomic.Int64
	retryBudget                       atomic.Int64
	defaultChannelModels              atomic.Value
	defaultChannelModelMapping        atomic.Value
	groupMaxTokenNum                  atomic.Int64
	groupConsumeLevelRatio            atomic.Value
	usageAlertThreshold               atomic.Int64 // default 0 means disabled
	usageAlertWhitelist               atomic.Value
	usageAlertMinAvgThreshold         atomic.Int64 // 前三天平均用量最低阈值，default 0 means no limit

	defaultWarnNotifyErrorRate uint64 = math.Float64bits(0.5)

	defaultHost    atomic.Value
	defaultMCPHost atomic.Value
	publicMCPHost  atomic.Value
	groupMCPHost   atomic.Value

	// fuzzyTokenThreshold is the text length threshold for fuzzy token calculation.
	// If text length is below this threshold, precise token counting is used.
	// If text length is at or above this threshold, approximate counting (length/4) is used.
	// Set to 0 to always use precise counting (default behavior).
	fuzzyTokenThreshold atomic.Int64
)

func init() {
	defaultChannelModels.Store(make(map[int][]string))
	defaultChannelModelMapping.Store(make(map[int]map[string]string))
	groupConsumeLevelRatio.Store(make(map[float64]float64))
	usageAlertWhitelist.Store(make([]string, 0))
	ipGroupsWhitelist.Store(make([]string, 0))
	ipBlacklist.Store(make([]string, 0))
	notifyNote.Store("")
	defaultHost.Store("")
	defaultMCPHost.Store("")
	publicMCPHost.Store("")
	groupMCPHost.Store("")
}

func GetRetryTimes() int64 {
	return retryTimes.Load()
}

func SetRetryTimes(times int64) {
	times = env.Int64("RETRY_TIMES", times)
	retryTimes.Store(times)
}

func GetRetryBudget() int64 {
	return retryBudget.Load()
}

func SetRetryBudget(seconds int64) {
	seconds = env.Int64("RETRY_BUDGET", seconds)
	retryBudget.Store(min(max(seconds, 0), MaxRetryBudgetSeconds))
}

func GetLogStorageHours() int64 {
	return logStorageHours.Load()
}

func SetLogStorageHours(hours int64) {
	hours = env.Int64("LOG_STORAGE_HOURS", hours)
	logStorageHours.Store(hours)
}

func GetRetryLogStorageHours() int64 {
	return retryLogStorageHours.Load()
}

func SetRetryLogStorageHours(hours int64) {
	hours = env.Int64("RETRY_LOG_STORAGE_HOURS", hours)
	retryLogStorageHours.Store(hours)
}

func GetLogDetailStorageHours() int64 {
	return atomic.LoadInt64(&logDetailStorageHours)
}

func SetLogDetailStorageHours(hours int64) {
	hours = env.Int64("LOG_DETAIL_STORAGE_HOURS", hours)
	atomic.StoreInt64(&logDetailStorageHours, hours)
}

func GetGroupChannelLogStorageHours() int64 {
	return groupChannelLogStorageHours.Load()
}

func SetGroupChannelLogStorageHours(hours int64) {
	hours = env.Int64("GROUP_CHANNEL_LOG_STORAGE_HOURS", hours)
	groupChannelLogStorageHours.Store(hours)
}

// GetEffectiveGroupChannelLogStorageHours returns the effective retention hours
// for group channel logs: non-zero overrides LogStorageHours; 0 inherits it.
func GetEffectiveGroupChannelLogStorageHours() int64 {
	if hours := GetGroupChannelLogStorageHours(); hours != 0 {
		return hours
	}

	return GetLogStorageHours()
}

func GetGroupChannelLogDetailStorageHours() int64 {
	return groupChannelLogDetailStorageHours.Load()
}

func SetGroupChannelLogDetailStorageHours(hours int64) {
	hours = env.Int64("GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS", hours)
	groupChannelLogDetailStorageHours.Store(hours)
}

// GetEffectiveGroupChannelLogDetailStorageHours returns the effective retention
// hours for group channel request details: non-zero overrides
// LogDetailStorageHours (negative disables storing details); 0 inherits it.
func GetEffectiveGroupChannelLogDetailStorageHours() int64 {
	if hours := GetGroupChannelLogDetailStorageHours(); hours != 0 {
		return hours
	}

	return GetLogDetailStorageHours()
}

func GetCleanLogBatchSize() int64 {
	return atomic.LoadInt64(&cleanLogBatchSize)
}

func SetCleanLogBatchSize(size int64) {
	size = env.Int64("CLEAN_LOG_BATCH_SIZE", size)
	atomic.StoreInt64(&cleanLogBatchSize, size)
}

func GetIPGroupsThreshold() int64 {
	return ipGroupsThreshold.Load()
}

func SetIPGroupsThreshold(threshold int64) {
	threshold = env.Int64("IP_GROUPS_THRESHOLD", threshold)
	ipGroupsThreshold.Store(threshold)
}

func GetIPGroupsBanThreshold() int64 {
	return ipGroupsBanThreshold.Load()
}

func SetIPGroupsBanThreshold(threshold int64) {
	threshold = env.Int64("IP_GROUPS_BAN_THRESHOLD", threshold)
	ipGroupsBanThreshold.Store(threshold)
}

// GetIPGroupsBanMode returns BanModeGroup or BanModeToken.
func GetIPGroupsBanMode() string {
	mode, _ := ipGroupsBanMode.Load().(string)
	if mode != BanModeToken {
		return BanModeGroup
	}

	return mode
}

// SetIPGroupsBanMode keeps BanModeGroup for every other value.
func SetIPGroupsBanMode(mode string) {
	if strings.EqualFold(strings.TrimSpace(env.String("IP_GROUPS_BAN_MODE", mode)), BanModeToken) {
		mode = BanModeToken
	} else {
		mode = BanModeGroup
	}

	ipGroupsBanMode.Store(mode)
}

// GetIPGroupsWhitelist returns the IP addresses and CIDR ranges the IP
// groups check leaves alone.
func GetIPGroupsWhitelist() []string {
	whitelist, _ := ipGroupsWhitelist.Load().([]string)
	return whitelist
}

func SetIPGroupsWhitelist(whitelist []string) {
	whitelist = env.JSON("IP_GROUPS_WHITELIST", whitelist)
	ipGroupsWhitelist.Store(whitelist)
}

// GetIPBlacklist returns the IP addresses and CIDR ranges no request of the
// API is served to.
func GetIPBlacklist() []string {
	blacklist, _ := ipBlacklist.Load().([]string)
	return blacklist
}

func SetIPBlacklist(blacklist []string) {
	blacklist = env.JSON("IP_BLACKLIST", blacklist)
	ipBlacklist.Store(blacklist)
	ipBlockList.Store(network.ParseIPList(blacklist))
}

// GetIPBlockList returns GetIPBlacklist parsed. A nil list blocks nothing.
func GetIPBlockList() *network.IPList {
	return ipBlockList.Load()
}

// AdminAPIAllowed reports whether the admin API may be called from the
// address. Without ADMIN_API_ALLOWED_IPS, every address may.
func AdminAPIAllowed(ip string) bool {
	allowlist := adminAPIAllowlist.Load()

	return allowlist == nil || allowlist.Contains(ip)
}

// setAdminAPIAllowlist parses the addresses the admin API may be called from,
// and returns the entries that are neither an IP address nor a CIDR range:
// they are left out. An empty setting leaves no list, which allows every
// address; a setting made of invalid entries only leaves an empty list, which
// allows none.
func setAdminAPIAllowlist(setting string) []string {
	if strings.TrimSpace(setting) == "" {
		adminAPIAllowlist.Store(nil)

		return nil
	}

	var (
		entries []string
		invalid []string
	)

	for entry := range strings.SplitSeq(setting, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}

		if network.IsIPListEntry(entry) {
			entries = append(entries, entry)

			continue
		}

		invalid = append(invalid, entry)
	}

	adminAPIAllowlist.Store(network.ParseIPList(entries))

	return invalid
}

func GetSaveAllLogDetail() bool {
	return saveAllLogDetail.Load()
}

func SetSaveAllLogDetail(enabled bool) {
	enabled = env.Bool("SAVE_ALL_LOG_DETAIL", enabled)
	saveAllLogDetail.Store(enabled)
}

func GetPreciseTokenCount() bool {
	return preciseTokenCount.Load()
}

func SetPreciseTokenCount(enabled bool) {
	enabled = env.Bool("PRECISE_TOKEN_COUNT", enabled)
	preciseTokenCount.Store(enabled)
}

func GetLogDetailRequestBodyMaxSize() int64 {
	return atomic.LoadInt64(&logDetailRequestBodyMaxSize)
}

func SetLogDetailRequestBodyMaxSize(size int64) {
	size = env.Int64("LOG_DETAIL_REQUEST_BODY_MAX_SIZE", size)
	atomic.StoreInt64(&logDetailRequestBodyMaxSize, size)
}

func GetLogDetailResponseBodyMaxSize() int64 {
	return atomic.LoadInt64(&logDetailResponseBodyMaxSize)
}

func SetLogDetailResponseBodyMaxSize(size int64) {
	size = env.Int64("LOG_DETAIL_RESPONSE_BODY_MAX_SIZE", size)
	atomic.StoreInt64(&logDetailResponseBodyMaxSize, size)
}

func GetDisableServe() bool {
	return disableServe.Load()
}

func SetDisableServe(disabled bool) {
	disabled = env.Bool("DISABLE_SERVE", disabled)
	disableServe.Store(disabled)
}

func GetDefaultChannelModels() map[int][]string {
	d, _ := defaultChannelModels.Load().(map[int][]string)
	return d
}

func SetDefaultChannelModels(models map[int][]string) {
	models = env.JSON("DEFAULT_CHANNEL_MODELS", models)
	for key, ms := range models {
		slices.Sort(ms)
		models[key] = slices.Compact(ms)
	}

	defaultChannelModels.Store(models)
}

func GetDefaultChannelModelMapping() map[int]map[string]string {
	d, _ := defaultChannelModelMapping.Load().(map[int]map[string]string)
	return d
}

func SetDefaultChannelModelMapping(mapping map[int]map[string]string) {
	mapping = env.JSON("DEFAULT_CHANNEL_MODEL_MAPPING", mapping)
	defaultChannelModelMapping.Store(mapping)
}

func GetGroupConsumeLevelRatio() map[float64]float64 {
	r, _ := groupConsumeLevelRatio.Load().(map[float64]float64)
	return r
}

func GetGroupConsumeLevelRatioStringKeyMap() map[string]float64 {
	ratio := GetGroupConsumeLevelRatio()

	stringMap := make(map[string]float64)
	for k, v := range ratio {
		stringMap[strconv.FormatFloat(k, 'f', -1, 64)] = v
	}

	return stringMap
}

func SetGroupConsumeLevelRatio(ratio map[float64]float64) {
	ratio = env.JSON("GROUP_CONSUME_LEVEL_RATIO", ratio)
	groupConsumeLevelRatio.Store(ratio)
}

// GetGroupMaxTokenNum returns max number of tokens per group, 0 means unlimited
func GetGroupMaxTokenNum() int64 {
	return groupMaxTokenNum.Load()
}

func SetGroupMaxTokenNum(num int64) {
	num = env.Int64("GROUP_MAX_TOKEN_NUM", num)
	groupMaxTokenNum.Store(num)
}

func GetNotifyNote() string {
	n, _ := notifyNote.Load().(string)
	return n
}

func SetNotifyNote(note string) {
	note = env.String("NOTIFY_NOTE", note)
	notifyNote.Store(note)
}

func GetDefaultHost() string {
	h, _ := defaultHost.Load().(string)
	return h
}

func SetDefaultHost(host string) {
	host = env.String("DEFAULT_HOST", host)
	defaultHost.Store(host)
}

func GetDefaultMCPHost() string {
	h := GetConfiguredDefaultMCPHost()
	if h == "" {
		return GetDefaultHost()
	}

	return h
}

func GetConfiguredDefaultMCPHost() string {
	h, _ := defaultMCPHost.Load().(string)
	return h
}

func SetDefaultMCPHost(host string) {
	host = env.String("DEFAULT_MCP_HOST", host)
	defaultMCPHost.Store(host)
}

func GetPublicMCPHost() string {
	h, _ := publicMCPHost.Load().(string)
	return h
}

func SetPublicMCPHost(host string) {
	host = env.String("PUBLIC_MCP_HOST", host)
	publicMCPHost.Store(host)
}

func GetGroupMCPHost() string {
	h, _ := groupMCPHost.Load().(string)
	return h
}

func SetGroupMCPHost(host string) {
	host = env.String("GROUP_MCP_HOST", host)
	groupMCPHost.Store(host)
}

func GetDefaultWarnNotifyErrorRate() float64 {
	return math.Float64frombits(atomic.LoadUint64(&defaultWarnNotifyErrorRate))
}

func SetDefaultWarnNotifyErrorRate(rate float64) {
	rate = env.Float64("DEFAULT_WARN_NOTIFY_ERROR_RATE", rate)
	atomic.StoreUint64(&defaultWarnNotifyErrorRate, math.Float64bits(rate))
}

func GetUsageAlertThreshold() int64 {
	return usageAlertThreshold.Load()
}

func SetUsageAlertThreshold(threshold int64) {
	threshold = env.Int64("USAGE_ALERT_THRESHOLD", threshold)
	usageAlertThreshold.Store(threshold)
}

func GetUsageAlertWhitelist() []string {
	w, _ := usageAlertWhitelist.Load().([]string)
	return w
}

func SetUsageAlertWhitelist(whitelist []string) {
	whitelist = env.JSON("USAGE_ALERT_WHITELIST", whitelist)
	usageAlertWhitelist.Store(whitelist)
}

func GetUsageAlertMinAvgThreshold() int64 {
	return usageAlertMinAvgThreshold.Load()
}

func SetUsageAlertMinAvgThreshold(threshold int64) {
	threshold = env.Int64("USAGE_ALERT_MIN_AVG_THRESHOLD", threshold)
	usageAlertMinAvgThreshold.Store(threshold)
}

func GetFuzzyTokenThreshold() int64 {
	return fuzzyTokenThreshold.Load()
}

func SetFuzzyTokenThreshold(threshold int64) {
	threshold = env.Int64("FUZZY_TOKEN_THRESHOLD", threshold)
	fuzzyTokenThreshold.Store(threshold)
}
