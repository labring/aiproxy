package model

import (
	"fmt"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
)

type ConsumeError struct {
	RequestAt  time.Time       `gorm:"index;index:idx_consume_error_group_reqat,priority:2"         json:"request_at"`
	CreatedAt  time.Time       `                                                                    json:"created_at"`
	GroupID    string          `gorm:"size:64;index;index:idx_consume_error_group_reqat,priority:1" json:"group_id"`
	RequestID  string          `gorm:"type:char(16);index"                                          json:"request_id"`
	TokenName  EmptyNullString `gorm:"size:32;not null"                                             json:"token_name"`
	Model      string          `gorm:"size:128"                                                     json:"model"`
	Content    string          `gorm:"type:text"                                                    json:"content"`
	ID         int             `gorm:"primaryKey"                                                   json:"id"`
	UsedAmount float64         `                                                                    json:"used_amount"`
	TokenID    int             `                                                                    json:"token_id"`
}

func (c *ConsumeError) MarshalJSON() ([]byte, error) {
	type Alias ConsumeError

	return sonic.Marshal(&struct {
		*Alias
		CreatedAt int64 `json:"created_at"`
		RequestAt int64 `json:"request_at"`
	}{
		Alias:     (*Alias)(c),
		CreatedAt: c.CreatedAt.UnixMilli(),
		RequestAt: c.RequestAt.UnixMilli(),
	})
}

func CreateConsumeError(
	requestID string,
	requestAt time.Time,
	group, tokenName, model, content string,
	usedAmount float64,
	tokenID int,
) error {
	return LogDB.Create(&ConsumeError{
		RequestID:  requestID,
		RequestAt:  requestAt,
		GroupID:    group,
		TokenName:  EmptyNullString(tokenName),
		Model:      model,
		Content:    content,
		UsedAmount: usedAmount,
		TokenID:    tokenID,
	}).Error
}

func SearchConsumeError(
	keyword, requestID, group, tokenName, model string,
	tokenID, page, perPage int,
	order string,
) ([]*ConsumeError, int64, error) {
	tx := LogDB.Model(&ConsumeError{})

	// Handle exact match conditions for non-zero values
	if group != "" {
		tx = tx.Where("group_id = ?", group)
	}

	if requestID != "" {
		tx = tx.Where("request_id = ?", requestID)
	}

	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}

	if model != "" {
		tx = tx.Where("model = ?", model)
	}

	if tokenID != 0 {
		tx = tx.Where("token_id = ?", tokenID)
	}

	// Handle keyword search for zero value fields
	if keyword != "" {
		var (
			conditions []string
			values     []any
		)

		if requestID == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "request_id ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "request_id LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if group == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "group_id ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "group_id LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if tokenName == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "token_name ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "token_name LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if model == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "model ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "model LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if len(conditions) > 0 {
			tx = tx.Where(fmt.Sprintf("(%s)", strings.Join(conditions, " OR ")), values...)
		}
	}

	var total int64

	err := tx.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	if total <= 0 {
		return nil, 0, nil
	}

	var errors []*ConsumeError

	limit, offset := toLimitOffset(page, perPage)
	err = tx.Order(getLogOrder(order)).Limit(limit).Offset(offset).Find(&errors).Error

	return errors, total, err
}
