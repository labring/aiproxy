package controller

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/controller/utils"
	"github.com/labring/aiproxy/core/middleware"
	"github.com/labring/aiproxy/core/model"
)

// auditLogMaxSpan is the longest time range a page of audit logs is taken
// from.
const auditLogMaxSpan = 30 * 24 * time.Hour

// GetAuditLogs godoc
//
//	@Summary		Get audit logs
//	@Description	Returns a page of the audit logs of the admin API, the latest first, from a time range of at most 30 days
//	@Tags			audit
//	@Produce		json
//	@Security		ApiKeyAuth
//	@Param			page			query		int		false	"Page number"
//	@Param			per_page		query		int		false	"Items per page"
//	@Param			start_timestamp	query		int		false	"Start timestamp (seconds or milliseconds)"
//	@Param			end_timestamp	query		int		false	"End timestamp (seconds or milliseconds)"
//	@Param			actor			query		string	false	"Filter by actor: admin_key or anonymous"
//	@Param			action			query		string	false	"Filter by action"
//	@Param			resource_type	query		string	false	"Filter by resource type"
//	@Param			resource_id		query		string	false	"Filter by resource id"
//	@Param			group			query		string	false	"Filter by group"
//	@Param			ip				query		string	false	"Filter by client address"
//	@Success		200				{object}	middleware.APIResponse{data=model.GetAuditLogsResult}
//	@Router			/api/audit_logs/ [get]
func GetAuditLogs(c *gin.Context) {
	page, perPage := utils.ParsePageParams(c)

	startTime, endTime := utils.ParseTimeRange(c, auditLogMaxSpan)

	result, err := model.GetAuditLogs(
		page,
		perPage,
		model.AuditLogFilter{
			Actor:        c.Query("actor"),
			Action:       c.Query("action"),
			ResourceType: c.Query("resource_type"),
			ResourceID:   c.Query("resource_id"),
			Group:        c.Query("group"),
			IP:           c.Query("ip"),
			StartAt:      startTime,
			EndAt:        endTime,
		},
	)
	if err != nil {
		middleware.ErrorResponse(c, http.StatusInternalServerError, err.Error())

		return
	}

	middleware.SuccessResponse(c, result)
}
