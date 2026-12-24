package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/common/network"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/common/oncall"
	log "github.com/sirupsen/logrus"
)

type Option struct {
	Key   string `gorm:"size:64;primaryKey" json:"key"`
	Value string `gorm:"type:text"          json:"value"`
}

func GetAllOption() ([]*Option, error) {
	var options []*Option

	err := DB.Where(map[string]any{"key": optionKeys}).Find(&options).Error
	return options, err
}

func GetOption(key string) (*Option, error) {
	if !slices.Contains(optionKeys, key) {
		return nil, ErrUnknownOptionKey
	}

	var option Option

	err := DB.Where(map[string]any{"key": key}).First(&option).Error

	return &option, err
}

var (
	optionMap = make(map[string]string)
	// allowed option keys
	optionKeys []string
)

func InitOption2DB() error {
	err := initOptionMap()
	if err != nil {
		return err
	}

	err = loadOptionsFromDatabase(true)
	if err != nil {
		return err
	}

	return storeOptionMap()
}

func initOptionMap() error {
	optionMap["LogStorageHours"] = strconv.FormatInt(config.GetLogStorageHours(), 10)
	optionMap["RetryLogStorageHours"] = strconv.FormatInt(config.GetRetryLogStorageHours(), 10)
	optionMap["LogDetailStorageHours"] = strconv.FormatInt(config.GetLogDetailStorageHours(), 10)
	optionMap["GroupChannelLogStorageHours"] = strconv.FormatInt(
		config.GetGroupChannelLogStorageHours(),
		10,
	)
	optionMap["GroupChannelLogDetailStorageHours"] = strconv.FormatInt(
		config.GetGroupChannelLogDetailStorageHours(),
		10,
	)
	optionMap["CleanLogBatchSize"] = strconv.FormatInt(config.GetCleanLogBatchSize(), 10)
	optionMap["IPGroupsThreshold"] = strconv.FormatInt(config.GetIPGroupsThreshold(), 10)
	optionMap["IPGroupsBanThreshold"] = strconv.FormatInt(config.GetIPGroupsBanThreshold(), 10)
	optionMap["IPGroupsBanMode"] = config.GetIPGroupsBanMode()

	ipGroupsWhitelistJSON, err := sonic.Marshal(config.GetIPGroupsWhitelist())
	if err != nil {
		return err
	}

	optionMap["IPGroupsWhitelist"] = conv.BytesToString(ipGroupsWhitelistJSON)

	ipBlacklistJSON, err := sonic.Marshal(config.GetIPBlacklist())
	if err != nil {
		return err
	}

	optionMap["IPBlacklist"] = conv.BytesToString(ipBlacklistJSON)
	optionMap["SaveAllLogDetail"] = strconv.FormatBool(config.GetSaveAllLogDetail())
	optionMap["LogDetailRequestBodyMaxSize"] = strconv.FormatInt(
		config.GetLogDetailRequestBodyMaxSize(),
		10,
	)
	optionMap["LogDetailResponseBodyMaxSize"] = strconv.FormatInt(
		config.GetLogDetailResponseBodyMaxSize(),
		10,
	)
	optionMap["DisableServe"] = strconv.FormatBool(config.GetDisableServe())
	optionMap["RetryTimes"] = strconv.FormatInt(config.GetRetryTimes(), 10)
	optionMap["RetryBudget"] = strconv.FormatInt(config.GetRetryBudget(), 10)

	defaultChannelModelsJSON, err := sonic.Marshal(config.GetDefaultChannelModels())
	if err != nil {
		return err
	}

	optionMap["DefaultChannelModels"] = conv.BytesToString(defaultChannelModelsJSON)

	defaultChannelModelMappingJSON, err := sonic.Marshal(config.GetDefaultChannelModelMapping())
	if err != nil {
		return err
	}

	optionMap["DefaultChannelModelMapping"] = conv.BytesToString(defaultChannelModelMappingJSON)
	optionMap["GroupMaxTokenNum"] = strconv.FormatInt(config.GetGroupMaxTokenNum(), 10)

	groupConsumeLevelRatioJSON, err := sonic.Marshal(config.GetGroupConsumeLevelRatioStringKeyMap())
	if err != nil {
		return err
	}

	optionMap["GroupConsumeLevelRatio"] = conv.BytesToString(groupConsumeLevelRatioJSON)
	optionMap["NotifyNote"] = config.GetNotifyNote()
	optionMap["DefaultHost"] = config.GetDefaultHost()
	optionMap["DefaultMCPHost"] = config.GetConfiguredDefaultMCPHost()
	optionMap["PublicMCPHost"] = config.GetPublicMCPHost()
	optionMap["GroupMCPHost"] = config.GetGroupMCPHost()
	optionMap["DefaultWarnNotifyErrorRate"] = strconv.FormatFloat(
		config.GetDefaultWarnNotifyErrorRate(),
		'f',
		-1,
		64,
	)
	optionMap["UsageAlertThreshold"] = strconv.FormatInt(config.GetUsageAlertThreshold(), 10)

	usageAlertWhitelistJSON, err := sonic.Marshal(config.GetUsageAlertWhitelist())
	if err != nil {
		return err
	}

	optionMap["UsageAlertWhitelist"] = conv.BytesToString(usageAlertWhitelistJSON)
	optionMap["UsageAlertMinAvgThreshold"] = strconv.FormatInt(
		config.GetUsageAlertMinAvgThreshold(),
		10,
	)
	optionMap["FuzzyTokenThreshold"] = strconv.FormatInt(config.GetFuzzyTokenThreshold(), 10)
	optionMap["PreciseTokenCount"] = strconv.FormatBool(config.GetPreciseTokenCount())

	optionKeys = make([]string, 0, len(optionMap))
	for key := range optionMap {
		optionKeys = append(optionKeys, key)
	}

	return nil
}

func storeOptionMap() error {
	for key, value := range optionMap {
		err := saveOption(key, value)
		if err != nil {
			return err
		}
	}

	return nil
}

func loadOptionsFromDatabase(isInit bool) error {
	// First, load options from YAML config if available
	yamlOptions := make(map[string]string)

	yamlConfig := LoadYAMLConfig()
	if yamlConfig != nil && len(yamlConfig.Options) > 0 {
		yamlOptions = yamlConfig.Options
	}

	// Then load options from database
	// Skip options that are already set from YAML config
	options, err := GetAllOption()
	if err != nil {
		return err
	}

	for _, option := range options {
		// Skip if already loaded from YAML
		if v, ok := yamlOptions[option.Key]; ok {
			option.Value = v
		}

		err := updateOption(option.Key, option.Value, isInit)
		if err != nil {
			if !errors.Is(err, ErrUnknownOptionKey) {
				return fmt.Errorf(
					"failed to update option: %s, value: %s, error: %w",
					option.Key,
					option.Value,
					err,
				)
			}

			if isInit {
				log.Warnf("unknown option: %s, value: %s", option.Key, option.Value)
			}

			continue
		}

		if isInit {
			delete(optionMap, option.Key)
		}
	}

	return nil
}

func SyncOptions(ctx context.Context, wg *sync.WaitGroup, frequency time.Duration) {
	defer wg.Done()

	ticker := time.NewTicker(frequency)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := loadOptionsFromDatabase(false); err != nil {
				notify.ErrorThrottle(
					"syncOptions",
					time.Minute*5,
					"failed to sync options",
					err.Error(),
				)
				oncall.AlertDBError("SyncOptions", err)
			} else {
				oncall.ClearDBError("SyncOptions")
			}
		}
	}
}

func saveOption(key, value string) error {
	option := Option{
		Key:   key,
		Value: value,
	}
	result := DB.Save(&option)

	return HandleUpdateResult(result, "option:"+key)
}

func UpdateOption(key, value string) error {
	err := updateOption(key, value, false)
	if err != nil {
		return err
	}

	return saveOption(key, value)
}

func UpdateOptions(options map[string]string) error {
	errs := make([]error, 0)
	for key, value := range options {
		err := UpdateOption(key, value)
		if err != nil && !errors.Is(err, ErrUnknownOptionKey) {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

var ErrUnknownOptionKey = errors.New("unknown option key")

func toBool(value string) bool {
	result, _ := strconv.ParseBool(value)
	return result
}

//nolint:gocyclo
func updateOption(key, value string, isInit bool) (err error) {
	switch key {
	case "LogStorageHours":
		logStorageHours, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetLogStorageHours(logStorageHours)
	case "RetryLogStorageHours":
		retryLogStorageHours, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetRetryLogStorageHours(retryLogStorageHours)
	case "LogDetailStorageHours":
		logDetailStorageHours, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetLogDetailStorageHours(logDetailStorageHours)
	case "GroupChannelLogStorageHours":
		groupChannelLogStorageHours, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetGroupChannelLogStorageHours(groupChannelLogStorageHours)
	case "GroupChannelLogDetailStorageHours":
		groupChannelLogDetailStorageHours, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetGroupChannelLogDetailStorageHours(groupChannelLogDetailStorageHours)
	case "IPGroupsThreshold":
		ipGroupsThreshold, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetIPGroupsThreshold(ipGroupsThreshold)
	case "IPGroupsBanThreshold":
		ipGroupsBanThreshold, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetIPGroupsBanThreshold(ipGroupsBanThreshold)
	case "IPGroupsBanMode":
		config.SetIPGroupsBanMode(value)
	case "IPGroupsWhitelist":
		whitelist, err := parseIPListOption(value)
		if err != nil {
			return err
		}

		warnInvalidIPList("IPGroupsWhitelist", whitelist)
		config.SetIPGroupsWhitelist(whitelist)
	case "IPBlacklist":
		blacklist, err := parseIPListOption(value)
		if err != nil {
			return err
		}

		warnInvalidIPList("IPBlacklist", blacklist)
		config.SetIPBlacklist(blacklist)
	case "SaveAllLogDetail":
		config.SetSaveAllLogDetail(toBool(value))
	case "LogDetailRequestBodyMaxSize":
		logDetailRequestBodyMaxSize, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetLogDetailRequestBodyMaxSize(logDetailRequestBodyMaxSize)
	case "LogDetailResponseBodyMaxSize":
		logDetailResponseBodyMaxSize, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetLogDetailResponseBodyMaxSize(logDetailResponseBodyMaxSize)
	case "CleanLogBatchSize":
		cleanLogBatchSize, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetCleanLogBatchSize(cleanLogBatchSize)
	case "DisableServe":
		config.SetDisableServe(toBool(value))
	case "GroupMaxTokenNum":
		groupMaxTokenNum, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return err
		}

		if groupMaxTokenNum < 0 {
			return errors.New("group max token num must be greater than 0")
		}

		config.SetGroupMaxTokenNum(groupMaxTokenNum)
	case "DefaultChannelModels":
		var newModels map[int][]string

		err := sonic.Unmarshal(conv.StringToBytes(value), &newModels)
		if err != nil {
			return err
		}
		// check model config exist
		allModelsMap := make(map[string]struct{})
		for _, models := range newModels {
			for _, model := range models {
				allModelsMap[model] = struct{}{}
			}
		}

		allModels := make([]string, 0, len(allModelsMap))
		for model := range allModelsMap {
			allModels = append(allModels, model)
		}

		foundModels, missingModels, err := GetModelConfigWithModels(allModels)
		if err != nil {
			return err
		}

		if !isInit && len(missingModels) > 0 {
			sort.Strings(missingModels)
			return fmt.Errorf("model config not found: %v", missingModels)
		}

		if len(missingModels) > 0 {
			sort.Strings(missingModels)
			log.Errorf("model config not found: %v", missingModels)
		}

		allowedNewModels := make(map[int][]string)
		for t, ms := range newModels {
			for _, m := range ms {
				if slices.Contains(foundModels, m) {
					allowedNewModels[t] = append(allowedNewModels[t], m)
				}
			}
		}

		config.SetDefaultChannelModels(allowedNewModels)
	case "DefaultChannelModelMapping":
		var newMapping map[int]map[string]string

		err := sonic.Unmarshal(conv.StringToBytes(value), &newMapping)
		if err != nil {
			return err
		}

		config.SetDefaultChannelModelMapping(newMapping)
	case "RetryTimes":
		retryTimes, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return err
		}

		if retryTimes < 0 {
			return errors.New("retry times must be greater than 0")
		}

		config.SetRetryTimes(retryTimes)
	case "RetryBudget":
		retryBudget, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		if retryBudget < 0 || retryBudget > config.MaxRetryBudgetSeconds {
			return fmt.Errorf(
				"retry budget must be between 0 and %d seconds",
				config.MaxRetryBudgetSeconds,
			)
		}

		config.SetRetryBudget(retryBudget)
	case "GroupConsumeLevelRatio":
		var newGroupRpmRatio map[string]float64

		err := sonic.Unmarshal(conv.StringToBytes(value), &newGroupRpmRatio)
		if err != nil {
			return err
		}

		newGroupRpmRatioMap := make(map[float64]float64)
		for k, v := range newGroupRpmRatio {
			consumeLevel, err := strconv.ParseFloat(k, 64)
			if err != nil {
				return err
			}

			if consumeLevel < 0 {
				return errors.New("consume level must be greater than 0")
			}

			if v < 0 {
				return errors.New("rpm ratio must be greater than 0")
			}

			newGroupRpmRatioMap[consumeLevel] = v
		}

		config.SetGroupConsumeLevelRatio(newGroupRpmRatioMap)
	case "NotifyNote":
		config.SetNotifyNote(value)
	case "DefaultHost":
		config.SetDefaultHost(value)
	case "DefaultMCPHost":
		config.SetDefaultMCPHost(value)
	case "PublicMCPHost":
		config.SetPublicMCPHost(value)
	case "GroupMCPHost":
		config.SetGroupMCPHost(value)
	case "DefaultWarnNotifyErrorRate":
		rate, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return err
		}

		config.SetDefaultWarnNotifyErrorRate(rate)
	case "UsageAlertThreshold":
		threshold, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetUsageAlertThreshold(threshold)
	case "UsageAlertWhitelist":
		var whitelist []string

		err := sonic.Unmarshal(conv.StringToBytes(value), &whitelist)
		if err != nil {
			return err
		}

		config.SetUsageAlertWhitelist(whitelist)
	case "UsageAlertMinAvgThreshold":
		threshold, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		config.SetUsageAlertMinAvgThreshold(threshold)
	case "FuzzyTokenThreshold":
		threshold, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}

		if threshold < 0 {
			return errors.New("fuzzy token threshold must be greater than or equal to 0")
		}

		config.SetFuzzyTokenThreshold(threshold)
	case "PreciseTokenCount":
		config.SetPreciseTokenCount(toBool(value))
	default:
		return ErrUnknownOptionKey
	}

	return err
}

// parseIPListOption reads an option that holds a list of IP addresses and
// CIDR ranges.
func parseIPListOption(value string) ([]string, error) {
	var entries []string

	err := sonic.Unmarshal(conv.StringToBytes(value), &entries)

	return entries, err
}

// warnInvalidIPList tells which entries of an IP list option match nothing.
func warnInvalidIPList(name string, entries []string) {
	for _, entry := range entries {
		if !network.IsIPListEntry(entry) {
			log.Warnf(
				"%s: %q is neither an IP address nor a CIDR range, it matches nothing",
				name,
				entry,
			)
		}
	}
}
