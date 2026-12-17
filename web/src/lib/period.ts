import type { Token } from '@/types/token'

const DAY = 24 * 60 * 60 * 1000

/**
 * Whether the backend's lazy period reset has already crossed its boundary
 * for the token. The backend resets a period's usage only when a relay
 * request arrives after the boundary, so the stored
 * period_last_update_amount can still reflect the finished period. Mirrors
 * core/model/token.go NeedsPeriodReset:
 *
 * - daily: a new UTC calendar day has started since the last reset
 * - weekly: at least 7 days have passed
 * - monthly (and an empty type, which the backend treats as monthly): the
 *   calendar month has changed
 */
export function hasPeriodResetBoundaryPassed(token: Token, now = new Date()): boolean {
    if (!token.period_last_update_time) {
        return true
    }

    const lastUpdate = new Date(token.period_last_update_time)

    switch (token.period_type) {
        case 'daily': {
            const utcDayStart = (d: Date) =>
                Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate())
            return utcDayStart(now) > utcDayStart(lastUpdate)
        }
        case 'weekly':
            return now.getTime() - lastUpdate.getTime() >= 7 * DAY
        default:
            return (
                now.getUTCFullYear() > lastUpdate.getUTCFullYear() ||
                (now.getUTCFullYear() === lastUpdate.getUTCFullYear() &&
                    now.getUTCMonth() > lastUpdate.getUTCMonth())
            )
    }
}

/**
 * The next moment the period usage restarts, mirroring the boundaries the
 * backend checks in NeedsPeriodReset:
 *
 * - daily: the next UTC midnight
 * - weekly: the last reset plus 7 days, stepped forward past boundaries
 *   that have passed without a reset
 * - monthly (and an empty type, which the backend treats as monthly): the
 *   first UTC midnight of the month after the current one
 */
export function nextPeriodResetTime(token: Token, now = new Date()): Date | null {
    if (!token.period_quota || token.period_quota <= 0 || !token.period_last_update_time) {
        return null
    }

    switch (token.period_type) {
        case 'daily': {
            const utcDayStart = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())
            return new Date(utcDayStart + DAY)
        }
        case 'weekly': {
            const next = new Date(token.period_last_update_time)
            do {
                next.setUTCDate(next.getUTCDate() + 7)
            } while (next.getTime() <= now.getTime())
            return next
        }
        default:
            return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1))
    }
}
