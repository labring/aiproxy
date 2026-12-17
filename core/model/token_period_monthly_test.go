//nolint:testpackage
package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCalculateNextPeriodStartTimeAt(t *testing.T) {
	// A fixed reference point: 2026-12-17 12:00 UTC
	now := time.Date(2026, time.December, 17, 12, 0, 0, 0, time.UTC)

	// The lazy reset is triggered by NeedsPeriodReset, so the start it
	// records must lie in the period that trigger describes: otherwise the
	// token stays in the "needs reset" state and every request resets again.
	cases := []struct {
		name       string
		periodType EmptyNullString
		last       time.Time
		want       time.Time
	}{
		{
			name:       "monthly: starts at the current UTC month before the anchor day of month",
			periodType: PeriodTypeMonthly,
			// The 20th has not been reached yet in December.
			last: time.Date(2026, time.November, 20, 10, 0, 0, 0, time.UTC),
			want: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "monthly: starts at the current UTC month after the anchor day of month",
			periodType: PeriodTypeMonthly,
			last:       time.Date(2026, time.November, 5, 10, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "monthly: covers several months at once",
			periodType: PeriodTypeMonthly,
			last:       time.Date(2026, time.August, 20, 10, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "monthly: covers a year boundary",
			periodType: PeriodTypeMonthly,
			last:       time.Date(2025, time.December, 20, 10, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "monthly: anchors the first month at the set time",
			periodType: PeriodTypeMonthly,
			last:       time.Date(2026, time.December, 3, 10, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 3, 10, 0, 0, 0, time.UTC),
		},
		{
			name:       "empty type: treated like monthly",
			periodType: "",
			last:       time.Date(2026, time.November, 20, 10, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "monthly: ignores the server timezone",
			periodType: PeriodTypeMonthly,
			// 2026-11-30 20:00 UTC is already December in UTC+8; the period
			// still starts at the UTC month boundary.
			last: time.Date(2026, time.November, 30, 20, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60)),
			want: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:       "weekly: keeps whole weeks from the anchor",
			periodType: PeriodTypeWeekly,
			last:       time.Date(2026, time.December, 10, 9, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 17, 9, 0, 0, 0, time.UTC),
		},
		{
			name:       "weekly: stays on the anchor inside the running week",
			periodType: PeriodTypeWeekly,
			last:       time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC),
		},
		{
			name:       "daily: starts at the current UTC day",
			periodType: PeriodTypeDaily,
			last:       time.Date(2026, time.December, 16, 23, 0, 0, 0, time.UTC),
			want:       time.Date(2026, time.December, 17, 0, 0, 0, 0, time.UTC),
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateNextPeriodStartTimeAt(tt.last, tt.periodType, now)
			require.Equal(t, tt.want, got)
			// The recorded start must never lie ahead of now, and it must
			// close the period the reset was triggered for.
			require.False(t, got.After(now), "start %v is ahead of now", got)

			needsReset, err := periodToken(string(tt.periodType), got).needsPeriodResetAt(now)
			require.NoError(t, err)
			require.False(t, needsReset, "start %v still needs a reset", got)
		})
	}
}

func TestResetMonthlyTokenPeriodAdvancesOnceAtUTCMonthBoundary(t *testing.T) {
	withTestModelCacheDB(t, func() {
		todayStart := time.Now().UTC().Truncate(24 * time.Hour)
		monthStart := time.Date(todayStart.Year(), todayStart.Month(), 1, 0, 0, 0, 0, time.UTC)
		token := &Token{
			Name:                   "monthly-quota",
			PeriodQuota:            100,
			PeriodType:             PeriodTypeMonthly,
			PeriodLastUpdateTime:   monthStart.Add(-time.Nanosecond),
			PeriodLastUpdateAmount: 10,
			UsedAmount:             90,
			Status:                 TokenStatusEnabled,
		}
		require.NoError(t, DB.Create(token).Error)

		require.NoError(t, ResetTokenPeriodUsage(token.ID))

		afterFirstReset, err := GetTokenByID(token.ID)
		require.NoError(t, err)
		require.Equal(t, monthStart, afterFirstReset.PeriodLastUpdateTime.UTC())
		require.Equal(t, 90.0, afterFirstReset.PeriodLastUpdateAmount)

		// The reset moved the start into the current month, so the next
		// request finds a running period and counts its usage: 200 - 90 is
		// above the limit.
		require.NoError(
			t,
			DB.Model(&Token{}).Where("id = ?", token.ID).Update("used_amount", 200).Error,
		)

		current, err := GetTokenByID(token.ID)
		require.NoError(t, err)

		_, periodExceeded, err := current.GetEffectiveQuotaStatus()
		require.NoError(t, err)
		require.True(t, periodExceeded, "usage of the current month must count against the limit")
	})
}
