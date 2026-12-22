package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/balance"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/consume"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/common/ipblack"
	"github.com/labring/aiproxy/core/common/network"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/common/oncall"
	"github.com/labring/aiproxy/core/common/trylock"
	"github.com/labring/aiproxy/core/controller"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptors"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// AutoTestBannedModelsTask 自动测试被禁用的模型
func AutoTestBannedModelsTask(ctx context.Context) {
	ticker := time.NewTicker(time.Second * 30)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			controller.AutoTestBannedModels()
		}
	}
}

// DetectIPGroupsTask 检测 IP 使用多个 group 的情况
func DetectIPGroupsTask(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !trylock.Lock("runDetectIPGroups", time.Minute) {
				continue
			}

			detectIPGroups()
		}
	}
}

func detectIPGroups() {
	threshold := config.GetIPGroupsThreshold()
	if threshold < 1 {
		return
	}

	ipGroupList, err := model.GetIPGroups(int(threshold), time.Now().Add(-time.Hour), time.Now())
	if err != nil {
		notify.ErrorThrottle("detectIPGroups", time.Minute, "detect IP groups failed", err.Error())
		return
	}

	if len(ipGroupList) == 0 {
		return
	}

	banThreshold := config.GetIPGroupsBanThreshold()
	whitelist := network.ParseIPList(config.GetIPGroupsWhitelist())

	for ip, groups := range ipGroupList {
		// The customers of one office or campus share an address: using many
		// groups from it is no abuse.
		if whitelist.Contains(ip) {
			continue
		}

		slices.Sort(groups)

		groupsJSON, err := sonic.MarshalString(groups)
		if err != nil {
			notify.ErrorThrottle(
				"detectIPGroupsMarshal",
				time.Minute,
				"marshal IP groups failed",
				err.Error(),
			)

			continue
		}

		if banThreshold >= threshold && len(groups) >= int(banThreshold) {
			rowsAffected, err := banIPGroups(ip, groups, groupsJSON, banThreshold)
			if err != nil {
				notify.ErrorThrottle(
					"detectIPGroupsBan",
					time.Minute,
					"disable the groups or the tokens of an IP failed",
					err.Error(),
				)
			}

			if rowsAffected > 0 {
				ipblack.SetIPBlackAnyWay(ip, time.Hour*48)
			}

			continue
		}

		h := sha256.New()
		h.Write(conv.StringToBytes(groupsJSON))
		groupsHash := hex.EncodeToString(h.Sum(nil))
		hashKey := fmt.Sprintf("%s:%s", ip, groupsHash)

		notify.WarnThrottle(
			hashKey,
			time.Hour*3,
			fmt.Sprintf(
				"Potential abuse: IP %s is using %d groups (exceeds threshold of %d)",
				ip,
				len(groups),
				threshold,
			),
			groupsJSON,
		)
	}
}

// banIPGroups disables the groups an IP used, or the tokens of these groups
// by the ban mode, and leaves the reason on every one it disables. It
// returns how many of them changed.
func banIPGroups(
	ip string,
	groups []string,
	groupsJSON string,
	banThreshold int64,
) (rowsAffected int64, err error) {
	banReason := fmt.Sprintf(
		"Auto-banned: IP %s used %d groups in an hour (ban threshold %d)",
		ip,
		len(groups),
		banThreshold,
	)

	var disabled string

	if config.GetIPGroupsBanMode() == config.BanModeToken {
		disabled = "all tokens of these groups"
		rowsAffected, err = model.UpdateGroupTokensStatus(
			groups,
			model.TokenStatusDisabled,
			banReason,
		)
	} else {
		disabled = "all groups"
		rowsAffected, err = model.UpdateGroupsStatus(groups, model.GroupStatusDisabled, banReason)
	}

	if err != nil || rowsAffected == 0 {
		return rowsAffected, err
	}

	notify.Warn(
		fmt.Sprintf(
			"Suspicious activity: IP %s is using %d groups (exceeds ban threshold of %d). "+
				"IP and %s have been disabled.",
			ip,
			len(groups),
			banThreshold,
			disabled,
		),
		groupsJSON,
	)

	return rowsAffected, nil
}

// UsageAlertTask 用量异常告警任务
func UsageAlertTask(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !trylock.Lock("runUsageAlert", time.Hour) {
				continue
			}

			checkUsageAlert()
		}
	}
}

func checkUsageAlert() {
	threshold := config.GetUsageAlertThreshold()
	if threshold <= 0 {
		return
	}

	// 获取配置的白名单
	whitelist := config.GetUsageAlertWhitelist()

	// 获取前三天平均用量最低阈值
	minAvgThreshold := config.GetUsageAlertMinAvgThreshold()

	alerts, err := model.GetGroupUsageAlert(float64(threshold), float64(minAvgThreshold), whitelist)
	if err != nil {
		notify.ErrorThrottle(
			"usageAlertError",
			time.Minute*5,
			"check usage alert failed",
			err.Error(),
		)

		return
	}

	if len(alerts) == 0 {
		return
	}

	// 计算到明天 0 点的时间，确保每个 group 一天只告警一次
	now := time.Now()
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	lockDuration := tomorrow.Sub(now)

	// 过滤掉当天已经告警过的 group（通过 trylock 判断）
	var validAlerts []model.GroupUsageAlertItem
	for _, alert := range alerts {
		lockKey := "usageAlert:" + alert.GroupID
		// 尝试获取锁，如果获取失败说明当天已经告警过
		if trylock.Lock(lockKey, lockDuration) {
			validAlerts = append(validAlerts, alert)
		}
	}

	if len(validAlerts) == 0 {
		return
	}

	message := formatGroupUsageAlerts(validAlerts)
	notify.Warn(
		fmt.Sprintf("Detected %d groups with abnormal usage", len(validAlerts)),
		message,
	)
}

// formatGroupUsageAlerts 格式化告警消息
func formatGroupUsageAlerts(alerts []model.GroupUsageAlertItem) string {
	if len(alerts) == 0 {
		return ""
	}

	var result strings.Builder
	for _, alert := range alerts {
		fmt.Fprintf(&result, "GroupID: %s | 3-Day Avg: %.4f | Today: %.4f | Ratio: %.2fx\n",
			alert.GroupID,
			alert.ThreeDayAvgAmount,
			alert.TodayAmount,
			alert.Ratio)
	}

	return result.String()
}

// CleanLogTask 清理日志任务
func CleanLogTask(ctx context.Context) {
	// the interval should not be too large to avoid cleaning too much at once
	ticker := time.NewTicker(time.Second * 5)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !trylock.Lock("runCleanLog", time.Second*3) {
				continue
			}

			optimize := trylock.Lock("runOptimizeLog", time.Hour*24)

			err := model.CleanLog(int(config.GetCleanLogBatchSize()), optimize)
			if err != nil {
				notify.ErrorThrottle(
					"cleanLogError",
					time.Minute*5,
					"clean log failed",
					err.Error(),
				)
			}
		}
	}
}

// CleanAuditLogTask drops the audit logs of the requests the admin API
// rejected once they are out of retention. The audit logs of the requests it
// allowed are kept.
func CleanAuditLogTask(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// The lock lasts less than the interval, so the replicas take turns.
			if !trylock.Lock("runCleanAuditLog", time.Minute*55) {
				continue
			}

			err := cleanAuditLog()
			if err != nil {
				notify.ErrorThrottle(
					"cleanAuditLogError",
					time.Minute*30,
					"failed to clean the audit logs of the admin API",
					err.Error(),
				)
			}
		}
	}
}

// cleanAuditLog deletes the audit logs that are out of retention a batch at
// a time.
func cleanAuditLog() error {
	batchSize := int(config.GetCleanLogBatchSize())

	for {
		deleted, err := model.CleanAuditLog(batchSize)
		if err != nil {
			return err
		}

		if deleted == 0 {
			return nil
		}
	}
}

const (
	asyncUsagePollInterval    = time.Second * 3
	asyncUsageProcessingLease = time.Minute * 3
	asyncUsageBatchSize       = 50
	asyncUsageConcurrency     = 10
	asyncUsageMaxRetry        = 10
)

func AsyncUsagePollTask(ctx context.Context) {
	ticker := time.NewTicker(asyncUsagePollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for {
				fullBatch := processAsyncUsages(ctx)
				if !fullBatch {
					break
				}

				select {
				case <-ctx.Done():
					return
				default:
				}

				log.Debugf(
					"async usage poll: batch full, continue immediately batch_size=%d",
					asyncUsageBatchSize,
				)
			}
		}
	}
}

func processAsyncUsages(ctx context.Context) bool {
	infos, err := model.GetPendingAsyncUsages(asyncUsageBatchSize)
	if err != nil {
		notify.ErrorThrottle(
			"asyncUsagePoll",
			time.Minute*5,
			"get pending async usages failed",
			err.Error(),
		)

		return false
	}

	if len(infos) == 0 {
		return false
	}

	claimedInfos := make([]*model.AsyncUsageInfo, 0, len(infos))
	for _, info := range infos {
		claimed, err := claimAsyncUsage(info)
		if err != nil {
			notify.ErrorThrottle(
				"asyncUsageClaim",
				time.Minute*5,
				"claim async usage failed",
				err.Error(),
			)

			continue
		}

		if claimed {
			claimedInfos = append(claimedInfos, info)
		}
	}

	if len(claimedInfos) == 0 {
		return len(infos) == asyncUsageBatchSize
	}

	log.Debugf(
		"async usage poll: pending=%d claimed=%d batch_size=%d concurrency=%d",
		len(infos),
		len(claimedInfos),
		asyncUsageBatchSize,
		asyncUsageConcurrency,
	)

	sem := make(chan struct{}, asyncUsageConcurrency)

	var wg sync.WaitGroup

	for _, info := range claimedInfos {
		select {
		case <-ctx.Done():
			wg.Wait()
			return false
		case sem <- struct{}{}:
		}

		wg.Add(1)

		go func(info *model.AsyncUsageInfo) {
			defer wg.Done()
			defer func() {
				<-sem
			}()

			processOneAsyncUsage(ctx, info)
		}(info)
	}

	wg.Wait()

	return len(infos) == asyncUsageBatchSize
}

func claimAsyncUsage(info *model.AsyncUsageInfo) (bool, error) {
	now := time.Now()
	token := common.ShortUUID()
	leaseUntil := now.Add(asyncUsageProcessingLease)

	claimed, err := model.TryClaimAsyncUsageInfo(info, token, leaseUntil, now)
	if err != nil || !claimed {
		return claimed, err
	}

	log.Debugf(
		"async usage poll: claimed id=%d request_id=%s upstream_id=%s lease_until=%s",
		info.ID,
		info.RequestID,
		info.UpstreamID,
		leaseUntil.Format(time.RFC3339),
	)

	return true, nil
}

func processOneAsyncUsage(ctx context.Context, info *model.AsyncUsageInfo) {
	stopRenew := startAsyncUsageClaimRenewal(ctx, info)
	defer stopRenew()

	log.Debugf(
		"async usage poll: start id=%d request_id=%s upstream_id=%s mode=%d model=%s channel_id=%d retry=%d next_poll_at=%s",
		info.ID,
		info.RequestID,
		info.UpstreamID,
		info.Mode,
		info.Model,
		info.ChannelID,
		info.RetryCount,
		info.NextPollAt.Format(time.RFC3339),
	)

	channel, err := loadAsyncUsageChannel(info)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Debugf(
				"async usage poll: retry id=%d request_id=%s reason=channel_get_error err=%v",
				info.ID,
				info.RequestID,
				err,
			)
			scheduleAsyncUsageRetry(info, fmt.Errorf("get channel: %w", err))

			return
		}

		log.Debugf(
			"async usage poll: fail id=%d request_id=%s reason=channel_not_found err=%v",
			info.ID,
			info.RequestID,
			err,
		)
		markAsyncUsageFailed(info, "channel not found: "+err.Error())

		return
	}

	a, ok := adaptors.GetAdaptor(channel.Type)
	if !ok {
		log.Debugf(
			"async usage poll: fail id=%d request_id=%s reason=adaptor_not_found channel_type=%d",
			info.ID,
			info.RequestID,
			channel.Type,
		)
		markAsyncUsageFailed(
			info,
			fmt.Sprintf("adaptor not found for channel type %d", channel.Type),
		)

		return
	}

	fetcher, ok := a.(adaptor.AsyncUsageFetcher)
	if !ok {
		log.Debugf(
			"async usage poll: fail id=%d request_id=%s reason=fetcher_not_supported channel_type=%d",
			info.ID,
			info.RequestID,
			channel.Type,
		)
		markAsyncUsageFailed(info, "adaptor does not support async usage fetching")

		return
	}

	usage, usageContext, completed, err := fetcher.FetchAsyncUsage(ctx, adaptor.AsyncUsageRequest{
		Channel: channel,
		Info:    info,
		Store:   controller.AdaptorStore,
	})
	if err != nil {
		if completed {
			log.Debugf(
				"async usage poll: fail id=%d request_id=%s upstream_id=%s reason=upstream_final_error err=%v",
				info.ID,
				info.RequestID,
				info.UpstreamID,
				err,
			)
			markAsyncUsageFailed(info, err.Error())

			return
		}

		scheduleAsyncUsageRetry(info, err)

		return
	}

	if !completed {
		log.Debugf(
			"async usage poll: pending id=%d request_id=%s upstream_id=%s",
			info.ID,
			info.RequestID,
			info.UpstreamID,
		)
		touchAsyncUsagePollCursor(info)

		return
	}

	if err := completeAsyncUsage(ctx, info, usage, usageContext); err != nil {
		log.Debugf(
			"async usage poll: complete_error id=%d request_id=%s upstream_id=%s err=%v",
			info.ID,
			info.RequestID,
			info.UpstreamID,
			err,
		)
		scheduleAsyncUsageRetry(info, fmt.Errorf("complete failed: %w", err))

		return
	}

	log.Debugf(
		"async usage poll: completed id=%d request_id=%s upstream_id=%s input=%d output=%d total=%d",
		info.ID,
		info.RequestID,
		info.UpstreamID,
		usage.InputTokens,
		usage.OutputTokens,
		usage.TotalTokens,
	)
}

func loadAsyncUsageChannel(info *model.AsyncUsageInfo) (*model.Channel, error) {
	return model.GetChannelByID(info.ChannelID)
}

func startAsyncUsageClaimRenewal(
	ctx context.Context,
	info *model.AsyncUsageInfo,
) func() {
	done := make(chan struct{})
	interval := asyncUsageProcessingLease / 3

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				leaseUntil := time.Now().Add(asyncUsageProcessingLease)

				renewed, err := model.RenewAsyncUsageClaim(
					info.ID,
					info.ProcessingToken,
					leaseUntil,
				)
				if err != nil {
					notify.ErrorThrottle(
						"asyncUsageRenewClaim",
						time.Minute*5,
						"renew async usage claim failed",
						err.Error(),
					)

					continue
				}

				if !renewed {
					log.Debugf(
						"async usage poll: claim lost id=%d request_id=%s upstream_id=%s",
						info.ID,
						info.RequestID,
						info.UpstreamID,
					)

					return
				}

				info.NextPollAt = leaseUntil
			}
		}
	}()

	return func() {
		close(done)
	}
}

func completeAsyncUsage(
	ctx context.Context,
	info *model.AsyncUsageInfo,
	usage model.Usage,
	usageContext model.UsageContext,
) error {
	usageContext = usageContext.WithFallback(info.UsageContext)

	price := info.Price

	amount := consume.CalculateAmountDetailWithOptions(
		http.StatusOK,
		usage,
		usageContext,
		price,
		model.PriceSelectionOptions{
			DisableResolutionFuzzyMatch: info.DisableResolutionFuzzyMatch,
			RequestAt:                   info.RequestAt,
		},
	)
	selectedPrice := price.SelectConditionalPriceWithOptions(
		usage,
		usageContext,
		model.PriceSelectionOptions{
			DisableResolutionFuzzyMatch: info.DisableResolutionFuzzyMatch,
			RequestAt:                   info.RequestAt,
		},
	)
	selectedPrice.ConditionalPrices = nil

	if amount.UsedAmount > 0 && !info.BalanceConsumed {
		claimed, err := model.ClaimedAsyncUsageInfoExists(info)
		if err != nil {
			return fmt.Errorf("check async usage claim before charge: %w", err)
		}

		if !claimed {
			return errors.New("async usage claim lost")
		}

		charged, err := consumeAsyncUsageGroupBalance(ctx, info, amount.UsedAmount)
		if err != nil {
			notify.ErrorThrottle(
				"asyncUsageConsumeBalance",
				time.Minute*5,
				"consume async usage balance failed",
				err.Error(),
			)

			if !charged {
				return fmt.Errorf("consume async usage balance before charge: %w", err)
			}

			recordAsyncUsageConsumeError(info, amount.UsedAmount, err)
			log.Errorf(
				"consume async usage balance failed, complete without retry to avoid duplicate charge: id=%d request_id=%s upstream_id=%s amount=%f err=%v",
				info.ID,
				info.RequestID,
				info.UpstreamID,
				amount.UsedAmount,
				err,
			)
		} else if charged {
			info.BalanceConsumed = true
			if err := model.MarkAsyncUsageBalanceConsumed(info); err != nil {
				return fmt.Errorf("update async usage balance consumed: %w", err)
			}
		}
	}

	saved, err := model.SaveClaimedAsyncUsageResult(info, usage, usageContext, amount)
	if err != nil {
		return fmt.Errorf("update async usage info: %w", err)
	}

	if !saved {
		return errors.New("async usage claim lost")
	}

	info.Usage = usage
	info.UsageContext = usageContext
	info.Amount = amount
	info.Error = ""

	if err := updateAsyncUsageLog(info, usage, usageContext, selectedPrice, amount); err != nil {
		return err
	}

	completed, err := model.CompleteClaimedAsyncUsageInfo(info)
	if err != nil {
		return fmt.Errorf("complete async usage info: %w", err)
	}

	if !completed {
		return errors.New("async usage claim lost")
	}

	info.Status = model.AsyncUsageStatusCompleted

	model.BatchUpdateSummaryOnlyUsage(
		time.Now(),
		info.RequestAt,
		info.GroupID,
		model.ChannelScopeGlobal,
		info.ChannelID,
		info.Model,
		info.TokenID,
		info.TokenName,
		usage,
		amount,
		usageContext.ServiceTier,
		model.IsClaudeLongContextSummary(info.Model, usage),
	)

	return nil
}

func updateAsyncUsageLog(
	info *model.AsyncUsageInfo,
	usage model.Usage,
	usageContext model.UsageContext,
	selectedPrice model.Price,
	amount model.Amount,
) error {
	if err := model.UpdateLogUsageByRequestID(
		info.RequestID,
		usage,
		usageContext,
		selectedPrice,
		amount,
	); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}

		notify.ErrorThrottle(
			"asyncUsageUpdateLog",
			time.Minute*5,
			"update async usage log failed",
			err.Error(),
		)

		return fmt.Errorf("update async usage log: %w", err)
	}

	return nil
}

func scheduleAsyncUsageRetry(info *model.AsyncUsageInfo, err error) {
	info.RetryCount++
	info.Error = err.Error()
	info.NextPollAt = time.Now().Add(model.AsyncUsageBackoffDelay(info.RetryCount))

	if info.RetryCount >= asyncUsageMaxRetry {
		log.Debugf(
			"async usage poll: fail id=%d request_id=%s upstream_id=%s reason=max_retry retry=%d next_poll_at=%s err=%v",
			info.ID,
			info.RequestID,
			info.UpstreamID,
			info.RetryCount,
			info.NextPollAt.Format(time.RFC3339),
			err,
		)
		markAsyncUsageFailed(info, "max retry exceeded: "+err.Error())

		return
	}

	log.Debugf(
		"async usage poll: retry id=%d request_id=%s upstream_id=%s retry=%d next_poll_at=%s err=%v",
		info.ID,
		info.RequestID,
		info.UpstreamID,
		info.RetryCount,
		info.NextPollAt.Format(time.RFC3339),
		err,
	)

	if updateErr := model.RetryClaimedAsyncUsageInfo(info); updateErr != nil {
		notify.ErrorThrottle(
			"asyncUsageUpdateRetry",
			time.Minute*5,
			"update async usage retry failed",
			updateErr.Error(),
		)
	}
}

func touchAsyncUsagePollCursor(info *model.AsyncUsageInfo) {
	info.Error = ""
	info.NextPollAt = time.Now().Add(model.AsyncUsageDefaultPollDelay)

	if err := model.TouchClaimedAsyncUsageInfo(info); err != nil {
		notify.ErrorThrottle(
			"asyncUsageTouchPending",
			time.Minute*5,
			"touch pending async usage failed",
			err.Error(),
		)
	}
}

func consumeAsyncUsageGroupBalance(
	ctx context.Context,
	info *model.AsyncUsageInfo,
	amount float64,
) (bool, error) {
	if balance.Default == nil || info.GroupID == "" {
		return false, nil
	}

	group, err := model.CacheGetGroup(info.GroupID)
	if err != nil {
		return false, fmt.Errorf("get group: %w", err)
	}

	_, consumer, err := balance.Default.GetGroupRemainBalance(ctx, *group)
	if err != nil {
		return false, fmt.Errorf("get group balance: %w", err)
	}

	if consumer == nil {
		return false, nil
	}

	_, err = consumer.PostGroupConsume(ctx, info.TokenName, amount)

	return true, err
}

func recordAsyncUsageConsumeError(
	info *model.AsyncUsageInfo,
	amount float64,
	err error,
) {
	if err := model.CreateConsumeError(
		info.RequestID,
		info.RequestAt,
		info.GroupID,
		info.TokenName,
		info.Model,
		err.Error(),
		amount,
		info.TokenID,
	); err != nil {
		log.Error("failed to create async usage consume error: " + err.Error())
	}
}

func markAsyncUsageFailed(info *model.AsyncUsageInfo, errMsg string) {
	info.Status = model.AsyncUsageStatusFailed
	info.Error = errMsg

	updated, err := model.FailClaimedAsyncUsageInfo(info)
	if err != nil {
		notify.ErrorThrottle(
			"asyncUsageMarkFailed",
			time.Minute*5,
			"mark async usage failed",
			err.Error(),
		)

		return
	}

	if !updated {
		log.Debugf(
			"async usage poll: skip mark failed after claim lost id=%d request_id=%s upstream_id=%s",
			info.ID,
			info.RequestID,
			info.UpstreamID,
		)

		return
	}

	if err := model.IgnoreNotFound(
		model.UpdateLogAsyncUsageFailedByRequestID(info.RequestID, errMsg),
	); err != nil {
		notify.ErrorThrottle(
			"asyncUsageUpdateLogStatus",
			time.Minute*5,
			"update async usage log failure failed",
			err.Error(),
		)
	}
}

const (
	// KeyRedisConnection is the oncall key prefix for redis connection errors
	KeyRedisConnection = "redis_connection_error"
	// RedisHealthCheckInterval is how often to ping redis
	RedisHealthCheckInterval = 30 * time.Second
	// RedisErrorPersistDuration is how long redis errors must persist before triggering urgent alert
	RedisErrorPersistDuration = 2 * time.Minute
)

// RedisHealthCheckTask monitors Redis connection health
func RedisHealthCheckTask(ctx context.Context) {
	ticker := time.NewTicker(RedisHealthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkRedisHealth()
		}
	}
}

func checkRedisHealth() {
	if !common.RedisEnabled {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := common.RDB.Ping(ctx).Result()
	if err != nil {
		oncall.Alert(
			KeyRedisConnection,
			RedisErrorPersistDuration,
			"Redis Connection Error",
			"Redis ping failed: "+err.Error(),
		)

		return
	}

	// Clear error state if ping succeeds
	oncall.Clear(KeyRedisConnection)
}
