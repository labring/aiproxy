package model

import (
	"time"

	"github.com/bytedance/sonic"
)

type RetryLog struct {
	RequestBody           string          `json:"request_body,omitempty"`
	ResponseBody          string          `json:"response_body,omitempty"`
	RequestBodyTruncated  bool            `json:"request_body_truncated,omitempty"`
	ResponseBodyTruncated bool            `json:"response_body_truncated,omitempty"`
	RequestAt             time.Time       `json:"request_at"`
	RetryAt               time.Time       `json:"retry_at,omitempty"`
	TTFBMilliseconds      ZeroNullInt64   `json:"ttfb_milliseconds,omitempty"`
	CreatedAt             time.Time       `json:"created_at"                        gorm:"autoCreateTime;index"`
	Model                 string          `json:"model"                             gorm:"size:128"`
	RequestID             EmptyNullString `json:"request_id"                        gorm:"type:char(16);index:,where:request_id is not null"`
	ID                    int             `json:"id"                                gorm:"primaryKey"`
	ChannelID             int             `json:"channel,omitempty"`
	Code                  int             `json:"code,omitempty"                    gorm:"index"`
	Mode                  int             `json:"mode,omitempty"`
	RetryTimes            ZeroNullInt64   `json:"retry_times,omitempty"`
}

func (r *RetryLog) MarshalJSON() ([]byte, error) {
	type Alias RetryLog

	a := &struct {
		*Alias
		CreatedAt int64 `json:"created_at"`
		RequestAt int64 `json:"request_at"`
		RetryAt   int64 `json:"retry_at,omitempty"`
	}{
		Alias:     (*Alias)(r),
		CreatedAt: r.CreatedAt.UnixMilli(),
		RequestAt: r.RequestAt.UnixMilli(),
	}
	if !r.RetryAt.IsZero() {
		a.RetryAt = r.RetryAt.UnixMilli()
	}

	return sonic.Marshal(a)
}

func RecordRetryLog(
	requestID string,
	createAt time.Time,
	requestAt time.Time,
	retryAt time.Time,
	firstByteAt time.Time,
	code int,
	channelID int,
	modelName string,
	mode int,
	retryTimes int,
	requestDetail *RequestDetail,
) error {
	if createAt.IsZero() {
		createAt = time.Now()
	}

	if requestAt.IsZero() {
		requestAt = createAt
	}

	if firstByteAt.IsZero() || firstByteAt.Before(requestAt) {
		firstByteAt = requestAt
	}

	log := &RetryLog{
		RequestID:        EmptyNullString(requestID),
		RequestAt:        requestAt,
		CreatedAt:        createAt,
		RetryAt:          retryAt,
		TTFBMilliseconds: ZeroNullInt64(firstByteAt.Sub(requestAt).Milliseconds()),
		Code:             code,
		Model:            modelName,
		Mode:             mode,
		ChannelID:        channelID,
		RetryTimes:       ZeroNullInt64(retryTimes),
	}
	if requestDetail != nil {
		log.RequestBody = requestDetail.RequestBody
		log.ResponseBody = requestDetail.ResponseBody
		log.RequestBodyTruncated = requestDetail.RequestBodyTruncated
		log.ResponseBodyTruncated = requestDetail.ResponseBodyTruncated
	}

	return LogDB.Create(log).Error
}
