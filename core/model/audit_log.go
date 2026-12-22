package model

import (
	"time"

	"gorm.io/gorm"
)

const (
	// AuditActorAdminKey is the actor of a request that the admin key allowed.
	AuditActorAdminKey = "admin_key"

	// AuditActorAnonymous is the actor of a request whose credentials were
	// rejected.
	AuditActorAnonymous = "anonymous"

	// AuditLogAnonymousRetention is how long the records of rejected requests
	// are kept. Anyone can send those, while the records of the requests that
	// were allowed are kept for good.
	AuditLogAnonymousRetention = 30 * 24 * time.Hour
)

// AuditLog is one call to an audited endpoint of the admin API: what it asked
// for, whether it was allowed and who sent it. The operator is the admin key
// itself, which every caller of the admin API shares.
type AuditLog struct {
	ID        int       `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `gorm:"index"      json:"created_at"`

	Actor        string `gorm:"size:32"           json:"actor"`
	Action       string `gorm:"size:32"           json:"action"`
	GroupID      string `gorm:"size:64"           json:"group,omitempty"`
	Method       string `gorm:"size:8"            json:"method"`
	Path         string `gorm:"type:varchar(512)" json:"path"`
	Route        string `gorm:"size:128"          json:"route"`
	Query        string `gorm:"type:varchar(512)" json:"query,omitempty"`
	StatusCode   int    `gorm:"index"             json:"status_code"`
	ResourceType string `gorm:"size:32;index"     json:"resource_type"`
	ResourceID   string `gorm:"size:128;index"    json:"resource_id,omitempty"`

	IP            string `gorm:"size:45;index"      json:"ip,omitempty"`
	XForwardedFor string `gorm:"type:varchar(1024)" json:"x_forwarded_for,omitempty"`
	UserAgent     string `gorm:"type:varchar(256)"  json:"user_agent,omitempty"`
	RequestID     string `gorm:"size:32"            json:"request_id,omitempty"`
	LatencyMs     int64  `                          json:"latency_ms"`

	Detail string `gorm:"type:text" json:"detail,omitempty"`
}

// RecordAuditLog keeps one call to the admin API.
func RecordAuditLog(entry *AuditLog) error {
	return DB.Create(entry).Error
}

// AuditLogFilter narrows the audit logs a page is taken from. The zero value
// matches every record.
type AuditLogFilter struct {
	Actor        string
	Action       string
	ResourceType string
	ResourceID   string
	Group        string
	IP           string
	StartAt      time.Time
	EndAt        time.Time
}

type GetAuditLogsResult struct {
	AuditLogs []*AuditLog `json:"audit_logs"`
	Total     int64       `json:"total"`
}

// GetAuditLogs returns a page of audit logs, the latest first.
func GetAuditLogs(page, perPage int, filter AuditLogFilter) (*GetAuditLogsResult, error) {
	tx := DB.Model(&AuditLog{})

	if filter.Actor != "" {
		tx = tx.Where("actor = ?", filter.Actor)
	}

	if filter.Action != "" {
		tx = tx.Where("action = ?", filter.Action)
	}

	if filter.ResourceType != "" {
		tx = tx.Where("resource_type = ?", filter.ResourceType)
	}

	if filter.ResourceID != "" {
		tx = tx.Where("resource_id = ?", filter.ResourceID)
	}

	if filter.Group != "" {
		tx = tx.Where("group_id = ?", filter.Group)
	}

	if filter.IP != "" {
		tx = tx.Where("ip = ?", filter.IP)
	}

	if !filter.StartAt.IsZero() {
		tx = tx.Where("created_at >= ?", filter.StartAt)
	}

	if !filter.EndAt.IsZero() {
		tx = tx.Where("created_at <= ?", filter.EndAt)
	}

	var total int64

	err := tx.Count(&total).Error
	if err != nil {
		return nil, err
	}

	result := &GetAuditLogsResult{Total: total}
	if total == 0 {
		return result, nil
	}

	limit, offset := toLimitOffset(page, perPage)

	err = tx.Order("id desc").Limit(limit).Offset(offset).Find(&result.AuditLogs).Error
	if err != nil {
		return nil, err
	}

	return result, nil
}

// CleanAuditLog deletes the records of rejected requests that are out of
// retention, at most batchSize at a time, and reports how many it deleted.
func CleanAuditLog(batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = defaultCleanLogBatchSize
	}

	cutoff := time.Now().Add(-AuditLogAnonymousRetention)

	ids := DB.Model(&AuditLog{}).
		Where("actor = ? AND created_at < ?", AuditActorAnonymous, cutoff).
		Limit(batchSize).
		Select("id")

	result := DB.Session(&gorm.Session{SkipDefaultTransaction: true}).
		Where("id IN (?)", ids).
		Delete(&AuditLog{})

	return result.RowsAffected, result.Error
}
