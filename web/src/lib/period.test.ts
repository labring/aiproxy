import { describe, expect, it } from 'vitest'

import { hasPeriodResetBoundaryPassed, nextPeriodResetTime } from './period'
import type { Token } from '@/types/token'

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR

// A fixed reference point: 2026-12-15 12:00 UTC (inside December)
const NOW = new Date(Date.UTC(2026, 11, 15, 12, 0, 0))

function tokenWithPeriod(fields: Partial<Token>): Token {
    return {
        key: '',
        name: 'demo',
        group: 'ns-admin',
        subnets: null,
        models: null,
        status: 1,
        id: 1,
        quota: 0,
        used_amount: 100,
        request_count: 0,
        created_at: 0,
        expired_at: 0,
        accessed_at: 0,
        period_quota: 10,
        period_type: 'daily',
        period_last_update_time: 0,
        period_last_update_amount: 0,
        ...fields,
    } as Token
}

describe('hasPeriodResetBoundaryPassed', () => {
    it('treats a missing or zero last reset as passed', () => {
        expect(hasPeriodResetBoundaryPassed(tokenWithPeriod({ period_last_update_time: 0 }), NOW)).toBe(
            true
        )
    })

    it('daily: passes only after a new UTC day starts', () => {
        const sameDay = tokenWithPeriod({
            period_type: 'daily',
            period_last_update_time: Date.UTC(2026, 11, 15, 23, 59),
        })
        expect(hasPeriodResetBoundaryPassed(sameDay, NOW)).toBe(false)

        const previousDay = tokenWithPeriod({
            period_type: 'daily',
            period_last_update_time: Date.UTC(2026, 11, 14, 23, 59),
        })
        expect(hasPeriodResetBoundaryPassed(previousDay, NOW)).toBe(true)
    })

    it('weekly: passes after 7 days have elapsed', () => {
        const sixDaysAgo = tokenWithPeriod({
            period_type: 'weekly',
            period_last_update_time: NOW.getTime() - 6 * DAY,
        })
        expect(hasPeriodResetBoundaryPassed(sixDaysAgo, NOW)).toBe(false)

        const sevenDaysAgo = tokenWithPeriod({
            period_type: 'weekly',
            period_last_update_time: NOW.getTime() - 7 * DAY,
        })
        expect(hasPeriodResetBoundaryPassed(sevenDaysAgo, NOW)).toBe(true)
    })

    it('monthly and empty type: passes when the month has changed', () => {
        const sameMonth = tokenWithPeriod({
            period_type: 'monthly',
            period_last_update_time: Date.UTC(2026, 11, 1),
        })
        expect(hasPeriodResetBoundaryPassed(sameMonth, NOW)).toBe(false)

        const previousMonth = tokenWithPeriod({
            period_type: 'monthly',
            period_last_update_time: Date.UTC(2026, 10, 30, 23, 59),
        })
        expect(hasPeriodResetBoundaryPassed(previousMonth, NOW)).toBe(true)

        const emptyTypePreviousMonth = tokenWithPeriod({
            period_type: null,
            period_last_update_time: Date.UTC(2026, 10, 15, 12, 0),
        })
        expect(hasPeriodResetBoundaryPassed(emptyTypePreviousMonth, NOW)).toBe(true)
    })
})

describe('nextPeriodResetTime', () => {
    it('returns null for tokens without a period limit', () => {
        expect(
            nextPeriodResetTime(tokenWithPeriod({ period_quota: 0, period_last_update_time: 1 }), NOW)
        ).toBeNull()
        expect(
            nextPeriodResetTime(tokenWithPeriod({ period_last_update_time: 0 }), NOW)
        ).toBeNull()
    })

    it('daily: refreshes at the next UTC midnight', () => {
        // Even while the period is still running, the backend's daily
        // boundary is the calendar-day change, not 24h after the reset.
        const token = tokenWithPeriod({
            period_type: 'daily',
            period_last_update_time: Date.UTC(2026, 11, 15, 9, 0),
        })

        const next = nextPeriodResetTime(token, NOW)
        expect(next?.getTime()).toBe(Date.UTC(2026, 11, 16, 0, 0))
        expect(next!.getTime()).toBeGreaterThan(NOW.getTime())
    })

    it('daily: steps the refresh past boundaries that have not been reset yet', () => {
        // The last reset happened two days ago, so two daily boundaries have
        // passed without a relay request; the upcoming reset lands on the
        // next UTC day start after now.
        const lastUpdate = Date.UTC(2026, 11, 13, 9, 0)
        const token = tokenWithPeriod({
            period_type: 'daily',
            period_last_update_time: lastUpdate,
        })

        const next = nextPeriodResetTime(token, NOW)
        expect(next?.getTime()).toBe(Date.UTC(2026, 11, 16, 0, 0))
        expect(next!.getTime()).toBeGreaterThan(NOW.getTime())
    })

    it('weekly: steps the refresh past boundaries that have not been reset yet', () => {
        // 14 days have passed since the last reset, so the next 7-day
        // boundary ahead of now is the third one after the last reset.
        const token = tokenWithPeriod({
            period_type: 'weekly',
            period_last_update_time: Date.UTC(2026, 11, 1, 9, 0),
        })

        const next = nextPeriodResetTime(token, NOW)
        expect(next?.getTime()).toBe(Date.UTC(2026, 11, 22, 9, 0))
        expect(next!.getTime()).toBeGreaterThan(NOW.getTime())
    })

    it('monthly: refreshes at the first midnight of the next month', () => {
        // The backend resets when the UTC calendar month has changed, so the
        // upcoming boundary is the month start, not one month after the
        // last reset.
        const token = tokenWithPeriod({
            period_type: 'monthly',
            period_last_update_time: Date.UTC(2026, 10, 20, 15, 30),
        })

        const next = nextPeriodResetTime(token, NOW)
        expect(next?.getTime()).toBe(Date.UTC(2027, 0, 1, 0, 0))
        expect(next!.getTime()).toBeGreaterThan(NOW.getTime())
    })

    it('treats an empty type as monthly for the next refresh', () => {
        const token = tokenWithPeriod({
            period_type: '',
            period_last_update_time: Date.UTC(2026, 11, 10, 8, 0),
        })

        expect(nextPeriodResetTime(token, NOW)?.getTime()).toBe(Date.UTC(2027, 0, 1, 0, 0))
    })
})
