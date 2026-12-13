package consume

import (
	"time"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
)

func recordConsume(
	now time.Time,
	meta *meta.Meta,
	code int,
	firstByteAt time.Time,
	usage model.Usage,
	usageContext model.UsageContext,
	modelPrice model.Price,
	content string,
	ip string,
	requestDetail *model.RequestDetail,
	amount model.Amount,
	retryTimes int,
	downstreamResult bool,
	metadata map[string]string,
	upstreamID string,
	asyncUsageStatus model.AsyncUsageStatus,
) error {
	summaryServiceTier := usageContext.ServiceTier
	if !meta.ModelConfig.ShouldSummaryServiceTier() {
		summaryServiceTier = ""
	}

	summaryClaudeLongContext := meta.ModelConfig.ShouldSummaryClaudeLongContext() &&
		model.IsClaudeLongContextSummary(meta.OriginModel, usage)

	return model.BatchRecordLogs(
		now,
		meta.RequestID,
		meta.RequestAt,
		meta.RetryAt,
		firstByteAt,
		meta.Group.ID,
		code,
		meta.Channel.Scope,
		meta.Channel.ID,
		meta.OriginModel,
		meta.Token.ID,
		meta.Token.Name,
		meta.Endpoint,
		content,
		int(meta.Mode),
		ip,
		meta.XForwardedFor,
		retryTimes,
		requestDetail,
		downstreamResult,
		usage,
		usageContext,
		modelPrice,
		amount,
		meta.User,
		metadata,
		meta.PromptCacheKey,
		upstreamID,
		asyncUsageStatus,
		summaryServiceTier,
		summaryClaudeLongContext,
	)
}

func recordSummary(
	now time.Time,
	meta *meta.Meta,
	code int,
	firstByteAt time.Time,
	usage model.Usage,
	amount model.Amount,
	downstreamResult bool,
	serviceTier string,
) {
	if !meta.ModelConfig.ShouldSummaryServiceTier() {
		serviceTier = ""
	}

	summaryClaudeLongContext := meta.ModelConfig.ShouldSummaryClaudeLongContext() &&
		model.IsClaudeLongContextSummary(meta.OriginModel, usage)

	model.BatchUpdateSummary(
		now,
		meta.RequestAt,
		firstByteAt,
		meta.Group.ID,
		code,
		meta.Channel.Scope,
		meta.Channel.ID,
		meta.OriginModel,
		meta.Token.ID,
		meta.Token.Name,
		downstreamResult,
		usage,
		amount,
		serviceTier,
		summaryClaudeLongContext,
	)
}
