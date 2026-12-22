package model

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/conv"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ErrTokenNotFound = "token"
)

const (
	PeriodTypeDaily   = "daily"
	PeriodTypeWeekly  = "weekly"
	PeriodTypeMonthly = "monthly"
)

const (
	TokenStatusEnabled  = 1
	TokenStatusDisabled = 2
)

type Token struct {
	CreatedAt          time.Time       `json:"created_at"`
	ExpiredAt          time.Time       `json:"expired_at"` // zero means never expires
	Group              *Group          `json:"-"                     gorm:"foreignKey:GroupID"`
	Key                string          `json:"key"                   gorm:"type:varchar(48)"`
	KeyHash            string          `json:"-"                     gorm:"type:varchar(64);uniqueIndex"`
	KeyPreview         string          `json:"key_preview,omitempty" gorm:"size:16"`
	Name               EmptyNullString `json:"name"                  gorm:"size:32;index;uniqueIndex:idx_group_name;not null"`
	GroupID            string          `json:"group"                 gorm:"size:64;index;uniqueIndex:idx_group_name"`
	Scope              ChannelScope    `json:"scope"                 gorm:"size:16;index"`
	Subnets            []string        `json:"subnets"               gorm:"serializer:fastjson;type:text"`
	Models             []string        `json:"models"                gorm:"serializer:fastjson;type:text"`
	Sets               []string        `json:"sets"                  gorm:"serializer:fastjson;type:text"`
	GroupChannelModels []string        `json:"group_channel_models"  gorm:"serializer:fastjson;type:text"`
	GroupChannelSets   []string        `json:"group_channel_sets"    gorm:"serializer:fastjson;type:text"`
	Status             int             `json:"status"                gorm:"default:1;index"`
	BanReason          string          `json:"ban_reason,omitempty"  gorm:"size:255"`
	ID                 int             `json:"id"                    gorm:"primaryKey"`

	UsedAmount               float64 `json:"used_amount"                 gorm:"index"`
	RequestCount             int     `json:"request_count"               gorm:"index"`
	GroupChannelUsedAmount   float64 `json:"group_channel_used_amount"   gorm:"index"`
	GroupChannelRequestCount int     `json:"group_channel_request_count" gorm:"index"`

	Quota                  float64         `json:"quota"`
	PeriodQuota            float64         `json:"period_quota"`
	PeriodType             EmptyNullString `json:"period_type"               gorm:"size:20"` // daily, weekly, monthly, default is monthly
	PeriodLastUpdateTime   time.Time       `json:"period_last_update_time"`                  // Last time period was reset
	PeriodLastUpdateAmount float64         `json:"period_last_update_amount"`                // Total usage at last period reset
}

func (t *Token) BeforeCreate(_ *gorm.DB) error {
	if t.Key == "" && t.KeyHash == "" {
		t.Key = generateKey()
	}

	// every token stores its hash; hashed tokens leave Key empty so the raw
	// value only exists in the create/rotate response
	if t.Key != "" && t.KeyHash == "" {
		t.KeyHash = HashTokenKey(t.Key)
	}

	// Initialize period start time to current time if period quota is set
	if t.PeriodQuota > 0 && t.PeriodLastUpdateTime.IsZero() {
		t.PeriodLastUpdateTime = time.Now()
	}

	return nil
}

func (t *Token) BeforeSave(_ *gorm.DB) error {
	if len(t.Name) > 32 {
		return errors.New("token name is too long")
	}

	if t.Scope != "" {
		t.Scope = ParseChannelScope(string(t.Scope))
	}

	if !ValidTokenChannelScope(t.Scope) {
		return errors.New("invalid token scope")
	}

	return nil
}

// GetEffectiveQuotaStatus returns the effective quota status for token
func (t *Token) GetEffectiveQuotaStatus() (totalExceeded, periodExceeded bool, err error) {
	// Check total quota (if set)
	if t.Quota > 0 && t.UsedAmount >= t.Quota {
		totalExceeded = true
	}

	if t.PeriodQuota > 0 {
		// Check if we need to reset period usage
		if needsReset, err := t.NeedsPeriodReset(); err != nil {
			return false, false, err
		} else if needsReset {
			// Period usage should be considered as reset (0) but we don't modify the struct here
			// The actual database reset should be handled separately
			periodExceeded = false // Consider as reset, so no period limit exceeded

			// Trigger async period reset - don't wait for it to complete
			go func() {
				if err := ResetTokenPeriodUsage(t.ID); err != nil {
					log.Error("failed to reset token period usage: " + err.Error())
				}
			}()
		} else {
			// Period is still valid, check against current usage
			// Calculate period usage: current total - last recorded total at period reset
			periodUsage := t.UsedAmount - t.PeriodLastUpdateAmount
			if periodUsage >= t.PeriodQuota {
				periodExceeded = true
			}
		}
	}

	return totalExceeded, periodExceeded, nil
}

// NeedsPeriodReset checks if the period usage should be reset
// Uses PeriodLastUpdateTime to determine when the last period reset occurred
func (t *Token) NeedsPeriodReset() (bool, error) {
	return t.needsPeriodResetAt(time.Now())
}

// needsPeriodResetAt is NeedsPeriodReset against a fixed clock, so tests can
// pin the calendar boundaries deterministically.
func (t *Token) needsPeriodResetAt(now time.Time) (bool, error) {
	// If never been reset, use PeriodStartTime as baseline
	baseTime := t.PeriodLastUpdateTime
	if baseTime.IsZero() {
		return true, nil // Never initialized
	}

	// All calendar boundaries are UTC, like the daily case, so they do not
	// depend on the server's timezone.
	baseTime = baseTime.UTC()
	now = now.UTC()

	switch t.PeriodType {
	case "", PeriodTypeMonthly:
		// Check if we've crossed a month boundary since last reset
		if now.Year() > baseTime.Year() {
			return true, nil
		}

		if now.Year() == baseTime.Year() && now.Month() > baseTime.Month() {
			return true, nil
		}

		return false, nil
	case PeriodTypeWeekly:
		// Check if we've passed 7 days since last reset
		return now.Sub(baseTime) >= 7*24*time.Hour, nil
	case PeriodTypeDaily:
		// Daily quotas use UTC calendar days, not rolling 24-hour windows.
		baseDate := utcDayStart(baseTime)
		currentDate := utcDayStart(now)
		return currentDate.After(baseDate), nil
	default:
		return false, fmt.Errorf("unknown period type: %s", t.PeriodType)
	}
}

func utcDayStart(t time.Time) time.Time {
	return t.UTC().Truncate(24 * time.Hour)
}

const (
	keyChars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

func generateKey() string {
	key := make([]byte, 48)
	for i := range key {
		key[i] = keyChars[rand.IntN(len(keyChars))]
	}

	return conv.BytesToString(key)
}

// GenerateTokenKey returns a fresh raw key. Callers building hashed tokens
// capture the raw value before storing HashTokenKey(raw).
func GenerateTokenKey() string {
	return generateKey()
}

func getTokenOrder(order string) string {
	prefix, suffix, _ := strings.Cut(order, "-")
	switch prefix {
	case "name", "expired_at", "group", "used_amount", "request_count", "id", "created_at":
		switch suffix {
		case "asc":
			return prefix + " asc"
		default:
			return prefix + " desc"
		}
	default:
		return "id desc"
	}
}

func InsertToken(token *Token, autoCreateGroup, ignoreExist bool) error {
	if autoCreateGroup {
		group := &Group{
			ID: token.GroupID,
		}
		if err := OnConflictDoNothing().Create(group).Error; err != nil {
			return err
		}
	}

	maxTokenNum := config.GetGroupMaxTokenNum()

	err := DB.Transaction(func(tx *gorm.DB) error {
		if maxTokenNum > 0 {
			var count int64

			err := tx.Model(&Token{}).Where("group_id = ?", token.GroupID).Count(&count).Error
			if err != nil {
				return err
			}

			if count >= maxTokenNum {
				return errors.New("group max token num reached")
			}
		}

		if ignoreExist {
			return tx.
				Where("group_id = ? and name = ?", token.GroupID, token.Name).
				FirstOrCreate(token).Error
		}

		return tx.Create(token).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			if ignoreExist {
				return nil
			}
			return errors.New("token name already exists in this group")
		}

		return err
	}

	return nil
}

func GetTokens(
	group string,
	page, perPage int,
	order string,
	status int,
) (tokens []*Token, total int64, err error) {
	tx := DB.Model(&Token{})
	if group != "" {
		tx = tx.Where("group_id = ?", group)
	}

	if status != 0 {
		tx = tx.Where("status = ?", status)
	}

	err = tx.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	if total <= 0 {
		return nil, 0, nil
	}

	limit, offset := toLimitOffset(page, perPage)
	err = tx.Order(getTokenOrder(order)).Limit(limit).Offset(offset).Find(&tokens).Error

	return tokens, total, err
}

func SearchTokens(
	group, keyword string,
	page, perPage int,
	order string,
	status int,
	name, key string,
) (tokens []*Token, total int64, err error) {
	tx := DB.Model(&Token{})
	if group != "" {
		tx = tx.Where("group_id = ?", group)
	}

	if status != 0 {
		tx = tx.Where("status = ?", status)
	}

	if name != "" {
		tx = tx.Where("name = ?", name)
	}

	if key != "" {
		// hashed tokens store the hash, so match either form
		tx = tx.Where("key_hash = ?", HashTokenKey(key))
	}

	if keyword != "" {
		var (
			conditions []string
			values     []any
		)

		if group == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "group_id ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "group_id LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if name == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "name ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "name LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if key == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "key ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "key LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		// the only searchable fragment of a hashed key is its preview
		if !common.UsingSQLite {
			conditions = append(conditions, "key_preview ILIKE ? ESCAPE '!'")
		} else {
			conditions = append(conditions, "key_preview LIKE ? ESCAPE '!'")
		}

		values = append(values, likePattern(keyword))

		if !common.UsingSQLite {
			conditions = append(conditions, "models ILIKE ? ESCAPE '!'")
		} else {
			conditions = append(conditions, "models LIKE ? ESCAPE '!'")
		}

		values = append(values, likePattern(keyword))

		if len(conditions) > 0 {
			tx = tx.Where(fmt.Sprintf("(%s)", strings.Join(conditions, " OR ")), values...)
		}
	}

	err = tx.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	if total <= 0 {
		return nil, 0, nil
	}

	limit, offset := toLimitOffset(page, perPage)
	err = tx.Order(getTokenOrder(order)).Limit(limit).Offset(offset).Find(&tokens).Error

	return tokens, total, err
}

func SearchGroupTokens(
	group, keyword string,
	page, perPage int,
	order string,
	status int,
	name, key string,
) (tokens []*Token, total int64, err error) {
	if group == "" {
		return nil, 0, errors.New("group is empty")
	}

	tx := DB.Model(&Token{}).
		Where("group_id = ?", group)
	if name != "" {
		tx = tx.Where("name = ?", name)
	}

	if key != "" {
		tx = tx.Where("key_hash = ?", HashTokenKey(key))
	}

	if status != 0 {
		tx = tx.Where("status = ?", status)
	}

	if keyword != "" {
		var (
			conditions []string
			values     []any
		)

		if name == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "name ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "name LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		if key == "" {
			if !common.UsingSQLite {
				conditions = append(conditions, "key ILIKE ? ESCAPE '!'")
			} else {
				conditions = append(conditions, "key LIKE ? ESCAPE '!'")
			}

			values = append(values, likePattern(keyword))
		}

		// the only searchable fragment of a hashed key is its preview
		if !common.UsingSQLite {
			conditions = append(conditions, "key_preview ILIKE ? ESCAPE '!'")
		} else {
			conditions = append(conditions, "key_preview LIKE ? ESCAPE '!'")
		}

		values = append(values, likePattern(keyword))

		if !common.UsingSQLite {
			conditions = append(conditions, "models ILIKE ? ESCAPE '!'")
		} else {
			conditions = append(conditions, "models LIKE ? ESCAPE '!'")
		}

		values = append(values, likePattern(keyword))

		if len(conditions) > 0 {
			tx = tx.Where(fmt.Sprintf("(%s)", strings.Join(conditions, " OR ")), values...)
		}
	}

	err = tx.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	if total <= 0 {
		return nil, 0, nil
	}

	limit, offset := toLimitOffset(page, perPage)
	err = tx.Order(getTokenOrder(order)).Limit(limit).Offset(offset).Find(&tokens).Error

	return tokens, total, err
}

func GetTokenByKeyHash(keyHash string) (*Token, error) {
	if keyHash == "" {
		return nil, errors.New("key hash is empty")
	}

	var token Token

	err := DB.Where("key_hash = ?", keyHash).First(&token).Error

	return &token, HandleNotFound(err, ErrTokenNotFound)
}

func GetTokenByKeyForAuth(key string) (token *TokenCache, err error) {
	if key == "" {
		return nil, errors.New("no token provided")
	}

	// Both storage modes cache and look up under the KeyHash slot.
	token, err = CacheGetTokenByHash(HashTokenKey(key))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid token")
		}

		log.Error("get token from cache failed: " + err.Error())

		return nil, errors.New("token validation failed")
	}

	if token.Status == TokenStatusDisabled {
		return nil, fmt.Errorf("token (%s[%d]) is disabled", token.Name, token.ID)
	}

	if !time.Time(token.ExpiredAt).IsZero() && time.Time(token.ExpiredAt).Before(time.Now()) {
		return nil, fmt.Errorf("token (%s[%d]) is expired", token.Name, token.ID)
	}

	return token, nil
}

func ValidateTokenQuota(token *TokenCache) error {
	if token == nil {
		return errors.New("no token provided")
	}

	// Convert TokenCache to Token for quota checking
	tokenModel := Token{
		ID:                     token.ID,
		Quota:                  token.Quota,
		UsedAmount:             token.UsedAmount,
		PeriodQuota:            token.PeriodQuota,
		PeriodType:             EmptyNullString(token.PeriodType),
		PeriodLastUpdateTime:   time.Time(token.PeriodLastUpdateTime),
		PeriodLastUpdateAmount: token.PeriodLastUpdateAmount,
	}

	totalExceeded, periodExceeded, err := tokenModel.GetEffectiveQuotaStatus()
	if err != nil {
		return fmt.Errorf("token (%s[%d]) quota check failed: %w", token.Name, token.ID, err)
	}

	if totalExceeded {
		return fmt.Errorf("token (%s[%d]) total quota is exhausted", token.Name, token.ID)
	}

	if periodExceeded {
		return fmt.Errorf("token (%s[%d]) period quota is exhausted", token.Name, token.ID)
	}

	return nil
}

// GetAndValidateToken validates a token and checks quota limits
// This function is safe for concurrent use and handles period resets atomically
func GetAndValidateToken(key string) (token *TokenCache, err error) {
	token, err = GetTokenByKeyForAuth(key)
	if err != nil {
		return nil, err
	}

	if err := ValidateTokenQuota(token); err != nil {
		return nil, err
	}

	return token, nil
}

func GetGroupTokenByID(group string, id int) (*Token, error) {
	if id == 0 || group == "" {
		return nil, errors.New("id or group is empty")
	}

	token := Token{}
	err := DB.
		Where("id = ? and group_id = ?", id, group).
		First(&token).Error

	return &token, HandleNotFound(err, ErrTokenNotFound)
}

func GetTokenByID(id int) (*Token, error) {
	if id == 0 {
		return nil, errors.New("id is empty")
	}

	token := Token{ID: id}
	err := DB.First(&token, "id = ?", id).Error

	return &token, HandleNotFound(err, ErrTokenNotFound)
}

func UpdateTokenStatus(id, status int, banReason string) (err error) {
	token := Token{ID: id}
	defer func() {
		if err == nil {
			if err := CacheUpdateTokenStatus(token.KeyHash, status); err != nil {
				log.Error("update token status in cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Model(&token).
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where("id = ?", id).
		Updates(statusUpdate(status, banReason))

	return HandleUpdateResult(result, ErrTokenNotFound)
}

func UpdateGroupTokenStatus(group string, id, status int, banReason string) (err error) {
	if id == 0 || group == "" {
		return errors.New("id or group is empty")
	}

	token := Token{}
	defer func() {
		if err == nil {
			if err := CacheUpdateTokenStatus(token.KeyHash, status); err != nil {
				log.Error("update token status in cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Model(&token).
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where("id = ? and group_id = ?", id, group).
		Updates(statusUpdate(status, banReason))

	return HandleUpdateResult(result, ErrTokenNotFound)
}

// UpdateGroupTokensStatus sets the status of every token of the groups that
// has another one. It returns how many tokens changed.
func UpdateGroupTokensStatus(
	groups []string,
	status int,
	banReason string,
) (rowsAffected int64, err error) {
	if len(groups) == 0 {
		return 0, nil
	}

	// The cache of a token is keyed by its hash, so the hashes are read
	// before the update: they are the tokens whose cached status may be
	// stale afterwards.
	var keyHashes []string

	if err := DB.Model(&Token{}).
		Where("group_id IN (?) AND status != ?", groups, status).
		Pluck("key_hash", &keyHashes).
		Error; err != nil {
		return 0, err
	}

	result := DB.Model(&Token{}).
		Where("group_id IN (?) AND status != ?", groups, status).
		Updates(statusUpdate(status, banReason))
	if result.Error != nil {
		return 0, result.Error
	}

	for _, keyHash := range keyHashes {
		if err := CacheUpdateTokenStatus(keyHash, status); err != nil {
			log.Error("update token status in cache failed: " + err.Error())
		}
	}

	return result.RowsAffected, nil
}

func DeleteGroupTokenByID(groupID string, id int) (err error) {
	if id == 0 || groupID == "" {
		return errors.New("id or group is empty")
	}

	token := Token{ID: id, GroupID: groupID}
	defer func() {
		if err == nil {
			if err := CacheDeleteToken(token.KeyHash); err != nil {
				log.Error("delete token from cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where(token).
		Delete(&token)

	return HandleUpdateResult(result, ErrTokenNotFound)
}

func DeleteGroupTokensByIDs(group string, ids []int) (err error) {
	if group == "" {
		return errors.New("group is empty")
	}

	if len(ids) == 0 {
		return nil
	}

	tokens := make([]Token, len(ids))
	defer func() {
		if err == nil {
			for _, token := range tokens {
				if err := CacheDeleteToken(token.KeyHash); err != nil {
					log.Error("delete token from cache failed: " + err.Error())
				}
			}
		}
	}()

	return DB.Transaction(func(tx *gorm.DB) error {
		return tx.
			Clauses(clause.Returning{
				Columns: []clause.Column{
					{Name: "key_hash"},
				},
			}).
			Where("group_id = ?", group).
			Where("id IN (?)", ids).
			Delete(&tokens).
			Error
	})
}

func DeleteTokenByID(id int) (err error) {
	if id == 0 {
		return errors.New("id is empty")
	}

	token := Token{ID: id}
	defer func() {
		if err == nil {
			if err := CacheDeleteToken(token.KeyHash); err != nil {
				log.Error("delete token from cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where(token).
		Delete(&token)

	return HandleUpdateResult(result, ErrTokenNotFound)
}

// Rotate modes accepted by RotateToken; the empty mode keeps the current one.
const (
	TokenRotateModeKeep  = ""
	TokenRotateModeHash  = "hash"
	TokenRotateModePlain = "plain"
)

func RotateToken(id int, mode string, expiredAt *time.Time) (*Token, string, error) {
	return rotateToken("id = ?", []any{id}, mode, expiredAt)
}

func RotateGroupToken(
	group string,
	id int,
	mode string,
	expiredAt *time.Time,
) (*Token, string, error) {
	return rotateToken("id = ? and group_id = ?", []any{id, group}, mode, expiredAt)
}

// rotateToken replaces the key with a fresh one, optionally switching the
// storage mode and setting the expiry, and returns the updated token together
// with the raw key. The raw key is only available at rotation time for hashed
// tokens.
func rotateToken(
	where string,
	args []any,
	mode string,
	expiredAt *time.Time,
) (*Token, string, error) {
	current := &Token{}
	if err := DB.Where(where, args...).First(current).Error; err != nil {
		return nil, "", HandleNotFound(err, ErrTokenNotFound)
	}

	hashed := current.Key == ""

	switch mode {
	case TokenRotateModeKeep:
	case TokenRotateModeHash:
		hashed = true
	case TokenRotateModePlain:
		hashed = false
	default:
		return nil, "", fmt.Errorf("invalid rotate mode: %s", mode)
	}

	rawKey := generateKey()

	updates := map[string]any{
		"key_hash":    HashTokenKey(rawKey),
		"key_preview": "",
	}
	if hashed {
		updates["key"] = ""
		updates["key_preview"] = TokenKeyPreview(rawKey)
	} else {
		updates["key"] = rawKey
	}

	if expiredAt != nil {
		updates["expired_at"] = *expiredAt
	}

	token := &Token{ID: current.ID}
	result := DB.
		Model(token).
		Clauses(clause.Returning{}).
		Where(where, args...).
		Updates(updates)

	if err := HandleUpdateResult(result, ErrTokenNotFound); err != nil {
		return nil, "", err
	}

	for _, keyHash := range []string{current.KeyHash, token.KeyHash} {
		if keyHash == "" {
			continue
		}

		if err := CacheDeleteToken(keyHash); err != nil {
			log.Error("delete token from cache failed: " + err.Error())
		}
	}

	return token, rawKey, nil
}

func DeleteTokensByIDs(ids []int) (err error) {
	if len(ids) == 0 {
		return nil
	}

	tokens := make([]Token, len(ids))
	defer func() {
		if err == nil {
			for _, token := range tokens {
				if err := CacheDeleteToken(token.KeyHash); err != nil {
					log.Error("delete token from cache failed: " + err.Error())
				}
			}
		}
	}()

	return DB.Transaction(func(tx *gorm.DB) error {
		return tx.
			Clauses(clause.Returning{
				Columns: []clause.Column{
					{Name: "key_hash"},
				},
			}).
			Where("id IN (?)", ids).
			Delete(&tokens).
			Error
	})
}

type UpdateTokenRequest struct {
	Name               *string   `json:"name"`
	Subnets            *[]string `json:"subnets"`
	Models             *[]string `json:"models"`
	Sets               *[]string `json:"sets"`
	GroupChannelModels *[]string `json:"group_channel_models"`
	GroupChannelSets   *[]string `json:"group_channel_sets"`
	Scope              *string   `json:"scope"`
	Status             int       `json:"status"`
	// Quota system
	Quota                *float64 `json:"quota"`
	PeriodQuota          *float64 `json:"period_quota"`
	PeriodType           *string  `json:"period_type"`
	PeriodLastUpdateTime *int64   `json:"period_last_update_time"`
	// Unix milliseconds; nil keeps the current value, 0 clears the expiry
	ExpiredAt *int64 `json:"expired_at"`
}

func UpdateToken(id int, update UpdateTokenRequest) (token *Token, err error) {
	if id == 0 {
		return nil, errors.New("id is empty")
	}

	// First, get the current token to check if period_last_update_time is already initialized
	currentToken, err := GetTokenByID(id)
	if err != nil {
		return nil, err
	}

	token = &Token{
		ID:     id,
		Status: update.Status,
	}

	defer func() {
		if err == nil {
			if err := CacheDeleteToken(token.KeyHash); err != nil {
				log.Error("delete token from cache failed: " + err.Error())
			}
		}
	}()

	selects := []string{}
	if update.Name != nil && *update.Name != "" {
		token.Name = EmptyNullString(*update.Name)

		selects = append(selects, "name")
	}

	if update.Quota != nil {
		token.Quota = *update.Quota

		selects = append(selects, "quota")
	}

	if update.PeriodQuota != nil {
		token.PeriodQuota = *update.PeriodQuota

		selects = append(selects, "period_quota")

		// Start a fresh period when the limit is switched on, unless the
		// request sets the period start explicitly. That covers the first
		// time the limit is set, and re-enabling it after it was cleared:
		// while the limit is off the lazy reset never runs, so the stale
		// baseline would count the spending made while the limit was off
		// against the new limit.
		if update.PeriodLastUpdateTime == nil && *update.PeriodQuota > 0 &&
			(currentToken.PeriodLastUpdateTime.IsZero() || currentToken.PeriodQuota <= 0) {
			token.PeriodLastUpdateTime = time.Now()

			// The period starts now, so the usage counted against the new
			// limit must start from the usage the token already has: keeping
			// period_last_update_amount at the old value would count earlier
			// spending as this period's usage and block it until the next
			// period boundary.
			token.PeriodLastUpdateAmount = currentToken.UsedAmount

			selects = append(selects, "period_last_update_time", "period_last_update_amount")
		}
	}

	if update.PeriodType != nil {
		token.PeriodType = EmptyNullString(*update.PeriodType)

		selects = append(selects, "period_type")
	}

	if update.PeriodLastUpdateTime != nil {
		token.PeriodLastUpdateTime = time.UnixMilli(*update.PeriodLastUpdateTime)

		selects = append(selects, "period_last_update_time")
	}

	if update.ExpiredAt != nil {
		if *update.ExpiredAt > 0 {
			token.ExpiredAt = time.UnixMilli(*update.ExpiredAt)
		} else {
			token.ExpiredAt = time.Time{}
		}

		selects = append(selects, "expired_at")
	}

	if update.Subnets != nil {
		token.Subnets = *update.Subnets

		selects = append(selects, "subnets")
	}

	if update.Models != nil {
		token.Models = *update.Models

		selects = append(selects, "models")
	}

	if update.Sets != nil {
		token.Sets = *update.Sets

		selects = append(selects, "sets")
	}

	if update.GroupChannelModels != nil {
		token.GroupChannelModels = *update.GroupChannelModels

		selects = append(selects, "group_channel_models")
	}

	if update.GroupChannelSets != nil {
		token.GroupChannelSets = *update.GroupChannelSets

		selects = append(selects, "group_channel_sets")
	}

	if update.Scope != nil {
		scope := ParseChannelScope(*update.Scope)
		if *update.Scope != "" && scope == "" {
			return nil, errors.New("invalid token scope")
		}

		token.Scope = scope

		selects = append(selects, "scope")
	}

	if update.Status != 0 {
		// A new status comes without a reason: the one of an earlier ban
		// would no longer tell why the token has its status.
		selects = append(selects, "status", "ban_reason")
	}

	if len(selects) == 0 {
		return nil, errors.New("empty update request")
	}

	result := DB.
		Select(selects).
		Where("id = ?", id).
		Clauses(clause.Returning{}).
		Updates(token)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrDuplicatedKey) {
			return nil, errors.New("token name already exists in this group")
		}
	}

	return token, HandleUpdateResult(result, ErrTokenNotFound)
}

func UpdateGroupToken(
	id int,
	group string,
	update UpdateTokenRequest,
) (token *Token, err error) {
	if id == 0 || group == "" {
		return nil, errors.New("id or group is empty")
	}

	// First, get the current token to check if period_last_update_time is already initialized
	currentToken, err := GetGroupTokenByID(group, id)
	if err != nil {
		return nil, err
	}

	token = &Token{
		ID:      id,
		GroupID: group,
		Status:  update.Status,
	}

	defer func() {
		if err == nil {
			if err := CacheDeleteToken(token.KeyHash); err != nil {
				log.Error("delete token from cache failed: " + err.Error())
			}
		}
	}()

	selects := []string{}
	if update.Name != nil && *update.Name != "" {
		token.Name = EmptyNullString(*update.Name)

		selects = append(selects, "name")
	}

	if update.Quota != nil {
		token.Quota = *update.Quota

		selects = append(selects, "quota")
	}

	if update.PeriodQuota != nil {
		token.PeriodQuota = *update.PeriodQuota

		selects = append(selects, "period_quota")

		// Start a fresh period when the limit is switched on, unless the
		// request sets the period start explicitly. That covers the first
		// time the limit is set, and re-enabling it after it was cleared:
		// while the limit is off the lazy reset never runs, so the stale
		// baseline would count the spending made while the limit was off
		// against the new limit.
		if update.PeriodLastUpdateTime == nil && *update.PeriodQuota > 0 &&
			(currentToken.PeriodLastUpdateTime.IsZero() || currentToken.PeriodQuota <= 0) {
			token.PeriodLastUpdateTime = time.Now()

			// The period starts now, so the usage counted against the new
			// limit must start from the usage the token already has: keeping
			// period_last_update_amount at the old value would count earlier
			// spending as this period's usage and block it until the next
			// period boundary.
			token.PeriodLastUpdateAmount = currentToken.UsedAmount

			selects = append(selects, "period_last_update_time", "period_last_update_amount")
		}
	}

	if update.PeriodType != nil {
		token.PeriodType = EmptyNullString(*update.PeriodType)

		selects = append(selects, "period_type")
	}

	if update.PeriodLastUpdateTime != nil {
		token.PeriodLastUpdateTime = time.UnixMilli(*update.PeriodLastUpdateTime)

		selects = append(selects, "period_last_update_time")
	}

	if update.ExpiredAt != nil {
		if *update.ExpiredAt > 0 {
			token.ExpiredAt = time.UnixMilli(*update.ExpiredAt)
		} else {
			token.ExpiredAt = time.Time{}
		}

		selects = append(selects, "expired_at")
	}

	if update.Subnets != nil {
		token.Subnets = *update.Subnets

		selects = append(selects, "subnets")
	}

	if update.Models != nil {
		token.Models = *update.Models

		selects = append(selects, "models")
	}

	if update.Sets != nil {
		token.Sets = *update.Sets

		selects = append(selects, "sets")
	}

	if update.GroupChannelModels != nil {
		token.GroupChannelModels = *update.GroupChannelModels

		selects = append(selects, "group_channel_models")
	}

	if update.GroupChannelSets != nil {
		token.GroupChannelSets = *update.GroupChannelSets

		selects = append(selects, "group_channel_sets")
	}

	if update.Scope != nil {
		scope := ParseChannelScope(*update.Scope)
		if *update.Scope != "" && scope == "" {
			return nil, errors.New("invalid token scope")
		}

		token.Scope = scope

		selects = append(selects, "scope")
	}

	if update.Status != 0 {
		// A new status comes without a reason: the one of an earlier ban
		// would no longer tell why the token has its status.
		selects = append(selects, "status", "ban_reason")
	}

	if len(selects) == 0 {
		return nil, errors.New("empty update request")
	}

	result := DB.
		Select(selects).
		Where("id = ? and group_id = ?", id, group).
		Clauses(clause.Returning{}).
		Updates(token)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrDuplicatedKey) {
			return nil, errors.New("token name already exists in this group")
		}
	}

	return token, HandleUpdateResult(result, ErrTokenNotFound)
}

func UpdateTokenUsedAmount(id int, amount float64, requestCount int) (err error) {
	token := &Token{}
	defer func() {
		if amount > 0 && err == nil && (token.Quota > 0 || token.PeriodQuota > 0) {
			if err := CacheUpdateTokenUsedAmountOnlyIncrease(
				token.KeyHash,
				token.UsedAmount,
			); err != nil {
				log.Error("update token used amount in cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Model(token).
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
				{Name: "quota"},
				{Name: "used_amount"},
				{Name: "period_quota"},
			},
		}).
		Where("id = ?", id).
		Updates(
			map[string]any{
				"used_amount":   gorm.Expr("used_amount + ?", amount),
				"request_count": gorm.Expr("request_count + ?", requestCount),
			},
		)

	return HandleUpdateResult(result, ErrTokenNotFound)
}

func UpdateGroupChannelTokenUsedAmount(id int, amount float64, requestCount int) error {
	result := DB.
		Model(&Token{}).
		Where("id = ?", id).
		Updates(
			map[string]any{
				"group_channel_used_amount": gorm.Expr("group_channel_used_amount + ?", amount),
				"group_channel_request_count": gorm.Expr(
					"group_channel_request_count + ?",
					requestCount,
				),
			},
		)

	return HandleUpdateResult(result, ErrTokenNotFound)
}

// calculateNextPeriodStartTime finds the current period boundary. Daily and
// monthly quotas align to the UTC calendar (midnight, the first day of the
// month); weekly quotas retain their original cadence from lastUpdateTime.
func calculateNextPeriodStartTime(lastUpdateTime time.Time, periodType EmptyNullString) time.Time {
	return calculateNextPeriodStartTimeAt(lastUpdateTime, periodType, time.Now())
}

// calculateNextPeriodStartTimeAt is calculateNextPeriodStartTime against a
// fixed clock, so tests can pin the calendar boundaries deterministically.
//
// The result must lie inside the period that NeedsPeriodReset just declared
// over: a start that still belongs to the finished period keeps the token in
// the "needs reset" state and every request resets it again.
func calculateNextPeriodStartTimeAt(
	lastUpdateTime time.Time,
	periodType EmptyNullString,
	now time.Time,
) time.Time {
	if lastUpdateTime.IsZero() {
		// If never initialized, return current time
		return now
	}

	// If we haven't passed the period yet, no reset needed
	if !now.After(lastUpdateTime) {
		return lastUpdateTime
	}

	switch periodType {
	case "", PeriodTypeMonthly:
		// NeedsPeriodReset fires once the UTC calendar month has changed, so
		// the new period starts at the first moment of the current UTC month.
		// Stepping whole months from lastUpdateTime instead would return the
		// old start until its day of month is reached again.
		base := lastUpdateTime.UTC()
		current := now.UTC()

		if current.Year() == base.Year() && current.Month() == base.Month() {
			return lastUpdateTime
		}

		return time.Date(current.Year(), current.Month(), 1, 0, 0, 0, 0, time.UTC)

	case PeriodTypeWeekly:
		// Calculate how many complete weeks have passed since lastUpdateTime
		daysSinceLastUpdate := now.Sub(lastUpdateTime).Hours() / 24
		weeksPassed := int(daysSinceLastUpdate / 7)

		if weeksPassed == 0 {
			// Still in the same week period, no reset needed
			return lastUpdateTime
		}

		// Return the start of the most recent week period
		// This is lastUpdateTime + (weeksPassed * 7 days)
		return lastUpdateTime.Add(time.Duration(weeksPassed*7*24) * time.Hour)

	case PeriodTypeDaily:
		currentDayStart := utcDayStart(now)
		if !utcDayStart(lastUpdateTime).Before(currentDayStart) {
			return lastUpdateTime
		}

		return currentDayStart

	default:
		// Fallback to current time for unknown period types
		return now
	}
}

// ResetTokenPeriodUsage resets the period usage for a token with concurrency safety
// This updates PeriodLastUpdateTime and PeriodLastUpdateAmount to current values
func ResetTokenPeriodUsage(id int) error {
	token := &Token{}

	var newPeriodStartTime time.Time

	// Use database transaction with optimistic locking to prevent concurrent resets
	err := DB.Transaction(func(tx *gorm.DB) error {
		// First, read the current state with FOR UPDATE lock
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).
			First(token).Error; err != nil {
			return err
		}

		// Check if period still needs reset (another concurrent request might have already reset it)
		needsReset, err := token.NeedsPeriodReset()
		if err != nil {
			return err
		}

		// If period no longer needs reset, skip the update
		if !needsReset {
			return nil
		}

		// Calculate the correct next period start time based on period type
		newPeriodStartTime = calculateNextPeriodStartTime(
			token.PeriodLastUpdateTime,
			token.PeriodType,
		)

		if newPeriodStartTime.IsZero() {
			return errors.New("next period start time is zero")
		}

		// Perform the reset with the lock held - update period last update time and amount
		result := tx.
			Model(token).
			Clauses(clause.Returning{
				Columns: []clause.Column{
					{Name: "key_hash"},
				},
			}).
			Where("id = ?", id).
			Updates(
				map[string]any{
					"period_last_update_time": newPeriodStartTime,
					"period_last_update_amount": gorm.Expr(
						"used_amount",
					), // Set to current total usage
				},
			)

		return HandleUpdateResult(result, ErrTokenNotFound)
	})

	// Update cache only if database update succeeded
	if err == nil && token.KeyHash != "" && !newPeriodStartTime.IsZero() {
		if cacheErr := CacheResetTokenPeriodUsage(
			token.KeyHash,
			newPeriodStartTime,
			token.UsedAmount,
		); cacheErr != nil {
			log.Error("reset token period usage in cache failed: " + cacheErr.Error())
		}
	}

	return err
}

func UpdateTokenName(id int, name string) (err error) {
	token := &Token{ID: id}
	defer func() {
		if err == nil {
			if err := CacheUpdateTokenName(token.KeyHash, name); err != nil {
				log.Error("update token name in cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Model(token).
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where("id = ?", id).
		Update("name", name)
	if result.Error != nil && errors.Is(result.Error, gorm.ErrDuplicatedKey) {
		return errors.New("token name already exists in this group")
	}

	return HandleUpdateResult(result, ErrTokenNotFound)
}

func UpdateGroupTokenName(group string, id int, name string) (err error) {
	token := &Token{ID: id, GroupID: group}
	defer func() {
		if err == nil {
			if err := CacheUpdateTokenName(token.KeyHash, name); err != nil {
				log.Error("update token name in cache failed: " + err.Error())
			}
		}
	}()

	result := DB.
		Model(token).
		Clauses(clause.Returning{
			Columns: []clause.Column{
				{Name: "key_hash"},
			},
		}).
		Where("id = ? and group_id = ?", id, group).
		Update("name", name)
	if result.Error != nil && errors.Is(result.Error, gorm.ErrDuplicatedKey) {
		return errors.New("token name already exists in this group")
	}

	return HandleUpdateResult(result, ErrTokenNotFound)
}
