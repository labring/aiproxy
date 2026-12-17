package model_test

import (
	"testing"
	"time"

	"github.com/labring/aiproxy/core/model"
)

// limitUpdates are the two paths a limit change can take: the admin one and
// the group-scoped one the user console proxy uses.
var limitUpdates = []struct {
	name string
	call func(token *model.Token, periodQuota float64, periodType string) (*model.Token, error)
}{
	{
		name: "UpdateToken",
		call: func(token *model.Token, periodQuota float64, periodType string) (*model.Token, error) {
			return model.UpdateToken(token.ID, limitUpdate(periodQuota, periodType))
		},
	},
	{
		name: "UpdateGroupToken",
		call: func(token *model.Token, periodQuota float64, periodType string) (*model.Token, error) {
			return model.UpdateGroupToken(
				token.ID,
				token.GroupID,
				limitUpdate(periodQuota, periodType),
			)
		},
	},
}

// limitUpdate is the payload the console's Limit dialog sends.
func limitUpdate(periodQuota float64, periodType string) model.UpdateTokenRequest {
	quota := 0.0

	return model.UpdateTokenRequest{
		Quota:       &quota,
		PeriodQuota: &periodQuota,
		PeriodType:  &periodType,
	}
}

func TestReenablePeriodLimitAfterClearStartsFreshPeriod(t *testing.T) {
	for _, update := range limitUpdates {
		t.Run(update.name, func(t *testing.T) {
			openTokenTestDB(t)

			// A weekly limit set an hour ago, so its baseline predates the
			// spending made after the limit is cleared.
			token := model.Token{
				GroupID:                "test-group",
				Name:                   model.EmptyNullString("reenabled-token"),
				PeriodQuota:            100,
				PeriodType:             model.PeriodTypeWeekly,
				PeriodLastUpdateTime:   time.Now().Add(-time.Hour),
				PeriodLastUpdateAmount: 0,
				Status:                 model.TokenStatusEnabled,
			}

			if err := model.DB.Create(&token).Error; err != nil {
				t.Fatalf("create token: %v", err)
			}

			if _, err := update.call(&token, 0, ""); err != nil {
				t.Fatalf("clear period limit: %v", err)
			}

			if err := model.UpdateTokenUsedAmount(token.ID, 500, 1); err != nil {
				t.Fatalf("spend with the limit off: %v", err)
			}

			if _, err := update.call(&token, 100, model.PeriodTypeWeekly); err != nil {
				t.Fatalf("re-enable period limit: %v", err)
			}

			got, err := model.GetTokenByID(token.ID)
			if err != nil {
				t.Fatalf("get token: %v", err)
			}

			if got.PeriodLastUpdateAmount != 500 {
				t.Fatalf("expected the fresh period to start from the current usage 500, got %v",
					got.PeriodLastUpdateAmount)
			}

			// SQLite round-trips datetimes through strings, so the restart
			// time is compared with a small tolerance instead of exactly.
			age := time.Since(got.PeriodLastUpdateTime)
			if age < -time.Minute || age > time.Minute {
				t.Fatalf("expected the period to restart at the update, got a start %v ago", age)
			}

			totalExceeded, periodExceeded, err := got.GetEffectiveQuotaStatus()
			if err != nil {
				t.Fatalf("effective quota status: %v", err)
			}

			if periodExceeded || totalExceeded {
				t.Fatalf("expected the fresh period not to be exceeded, got period usage %v of %v",
					got.UsedAmount-got.PeriodLastUpdateAmount, got.PeriodQuota)
			}
		})
	}
}

func TestUpdateGroupTokenPeriodReSetKeepsRunningBaseline(t *testing.T) {
	openTokenTestDB(t)

	periodStart := time.Now().Add(-time.Hour)

	token := model.Token{
		GroupID:                "test-group",
		Name:                   model.EmptyNullString("limited-group-token"),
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
	updated, err := model.UpdateGroupToken(
		token.ID,
		token.GroupID,
		limitUpdate(20, model.PeriodTypeDaily),
	)
	if err != nil {
		t.Fatalf("update group token: %v", err)
	}

	if updated.PeriodLastUpdateAmount != 100 {
		t.Fatalf("expected baseline to stay 100, got %v", updated.PeriodLastUpdateAmount)
	}

	diff := updated.PeriodLastUpdateTime.Sub(periodStart)
	if diff < -time.Minute || diff > time.Minute {
		t.Fatalf(
			"expected period start time to stay %v, got %v",
			periodStart,
			updated.PeriodLastUpdateTime,
		)
	}
}
