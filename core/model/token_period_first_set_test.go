package model_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/model"
)

func openTokenTestDB(t *testing.T) {
	t.Helper()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "tokens.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
	})

	if err := db.AutoMigrate(&model.Token{}); err != nil {
		t.Fatalf("migrate tokens: %v", err)
	}
}

func TestUpdateTokenFirstPeriodSetBaselinesExistingUsage(t *testing.T) {
	openTokenTestDB(t)

	token := model.Token{
		GroupID:    "test-group",
		Name:       model.EmptyNullString("busy-token"),
		UsedAmount: 500,
		Status:     model.TokenStatusEnabled,
	}

	if err := model.DB.Create(&token).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	quota := 10.0
	periodType := model.PeriodTypeDaily

	updated, err := model.UpdateToken(token.ID, model.UpdateTokenRequest{
		PeriodQuota: &quota,
		PeriodType:  &periodType,
	})
	if err != nil {
		t.Fatalf("update token: %v", err)
	}

	// The period starts at the update, so its usage baseline must be the
	// usage the token already has: 0 here would count the whole spending
	// history against the new limit.
	if updated.PeriodLastUpdateAmount != 500 {
		t.Fatalf("expected baseline 500, got %v", updated.PeriodLastUpdateAmount)
	}

	if updated.PeriodLastUpdateTime.IsZero() {
		t.Fatal("expected period start time to be initialized")
	}

	totalExceeded, periodExceeded, err := updated.GetEffectiveQuotaStatus()
	if err != nil {
		t.Fatalf("effective quota status: %v", err)
	}

	if periodExceeded || totalExceeded {
		t.Fatal("expected the fresh period not to be exceeded")
	}
}

func TestUpdateGroupTokenFirstPeriodSetBaselinesExistingUsage(t *testing.T) {
	openTokenTestDB(t)

	token := model.Token{
		GroupID:    "test-group",
		Name:       model.EmptyNullString("busy-group-token"),
		UsedAmount: 500,
		Status:     model.TokenStatusEnabled,
	}

	if err := model.DB.Create(&token).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	quota := 10.0
	periodType := model.PeriodTypeDaily

	updated, err := model.UpdateGroupToken(token.ID, token.GroupID, model.UpdateTokenRequest{
		PeriodQuota: &quota,
		PeriodType:  &periodType,
	})
	if err != nil {
		t.Fatalf("update group token: %v", err)
	}

	if updated.PeriodLastUpdateAmount != 500 {
		t.Fatalf("expected baseline 500, got %v", updated.PeriodLastUpdateAmount)
	}
}

func TestUpdateTokenPeriodReSetKeepsRunningBaseline(t *testing.T) {
	openTokenTestDB(t)

	periodStart := time.Now().Add(-time.Hour)

	token := model.Token{
		GroupID:                "test-group",
		Name:                   model.EmptyNullString("limited-token"),
		UsedAmount:             105,
		PeriodQuota:            10,
		PeriodType:             model.PeriodTypeDaily,
		PeriodLastUpdateTime:   periodStart,
		PeriodLastUpdateAmount: 100,
		Status:                 model.TokenStatusEnabled,
	}

	if err := model.DB.Create(&token).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	// Raising the limit of a running period must not restart the period:
	// usage since the last reset keeps counting.
	newQuota := 20.0

	updated, err := model.UpdateToken(token.ID, model.UpdateTokenRequest{
		PeriodQuota: &newQuota,
	})
	if err != nil {
		t.Fatalf("update token: %v", err)
	}

	if updated.PeriodLastUpdateAmount != 100 {
		t.Fatalf("expected baseline to stay 100, got %v", updated.PeriodLastUpdateAmount)
	}

	// SQLite round-trips datetimes through strings with a shifted zone, so
	// the wall clock is compared with a small tolerance instead of exactly.
	diff := updated.PeriodLastUpdateTime.Sub(periodStart)
	if diff < -time.Minute || diff > time.Minute {
		t.Fatalf(
			"expected period start time to stay %v, got %v",
			periodStart,
			updated.PeriodLastUpdateTime,
		)
	}
}
