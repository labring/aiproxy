//nolint:testpackage
package model

import (
	"testing"
	"time"
)

func periodToken(periodType string, base time.Time) *Token {
	return &Token{
		PeriodType:           EmptyNullString(periodType),
		PeriodLastUpdateTime: base,
	}
}

func TestNeedsPeriodResetAtCalendarBoundaries(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name       string
		periodType string
		base       time.Time
		want       bool
	}{
		{
			name:       "zero baseline always needs a reset",
			periodType: PeriodTypeMonthly,
			base:       time.Time{},
			want:       true,
		},
		{
			name:       "monthly: resets when the UTC month changed",
			periodType: PeriodTypeMonthly,
			base:       time.Date(2026, time.November, 30, 23, 59, 30, 0, time.UTC),
			want:       true,
		},
		{
			name:       "monthly: ignores the local-timezone month",
			periodType: PeriodTypeMonthly,
			// 2026-11-30 20:00 UTC is 2026-12-01 04:00 in UTC+8, so both
			// this baseline and now fall into December there; a
			// local-timezone comparison would miss the November -> December
			// UTC boundary.
			base: time.Date(2026, time.November, 30, 20, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name:       "monthly: keeps the period inside the same UTC month",
			periodType: PeriodTypeMonthly,
			base:       time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC),
			want:       false,
		},
		{
			name:       "monthly: resets across a UTC year boundary",
			periodType: PeriodTypeMonthly,
			base:       time.Date(2025, time.December, 31, 23, 59, 0, 0, time.UTC),
			want:       true,
		},
		{
			name:       "empty type: treated like monthly",
			periodType: "",
			base:       time.Date(2026, time.November, 15, 12, 0, 0, 0, time.UTC),
			want:       true,
		},
		{
			name:       "weekly: keeps the period before 7 days have passed",
			periodType: PeriodTypeWeekly,
			base:       now.Add(-7*24*time.Hour + time.Second),
			want:       false,
		},
		{
			name:       "weekly: resets once 7 days have passed",
			periodType: PeriodTypeWeekly,
			base:       now.Add(-7 * 24 * time.Hour),
			want:       true,
		},
		{
			name:       "daily: resets when a new UTC day started",
			periodType: PeriodTypeDaily,
			base:       time.Date(2026, time.December, 14, 23, 59, 30, 0, time.UTC),
			want:       true,
		},
		{
			name:       "daily: keeps the period inside the same UTC day",
			periodType: PeriodTypeDaily,
			base:       time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC),
			want:       false,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := periodToken(tt.periodType, tt.base).needsPeriodResetAt(now)
			if err != nil {
				t.Fatalf("needsPeriodResetAt: %v", err)
			}

			if got != tt.want {
				t.Fatalf("needsPeriodResetAt(base=%s) = %v, want %v", tt.base, got, tt.want)
			}
		})
	}
}

func TestNeedsPeriodResetUnknownType(t *testing.T) {
	token := periodToken(
		"hourly",
		time.Date(2026, time.December, 14, 0, 0, 0, 0, time.UTC),
	)

	_, err := token.needsPeriodResetAt(
		time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC),
	)
	if err == nil {
		t.Fatalf("expected an error for unknown period type, got nil")
	}
}
