import { describe, expect, it } from 'vitest'
import type { TimeSeriesPoint } from '@/types/dashboard'
import { fillMissingPeriods } from './hooks'

const unix = (iso: string) => Date.parse(iso) / 1000

const point = (iso: string) => ({ timestamp: unix(iso), summary: [{ request_count: 1 }] }) as unknown as TimeSeriesPoint

const fill = (isos: string[], timespan: 'day' | 'month' | 'hour', timezone: string, from: string, to: string) =>
    fillMissingPeriods(isos.map(point), {
        timespan,
        timezone,
        start_timestamp: unix(from),
        end_timestamp: unix(to),
    }).map((p) => [new Date(p.timestamp! * 1000).toISOString().slice(0, 16), p.summary?.length])

describe('fillMissingPeriods', () => {
    it('keeps days grouped at midnight of the selected time zone', () => {
        expect(fill(['2026-03-02T00:00:00+08:00'], 'day', 'Asia/Shanghai',
            '2026-03-01T00:00:00+08:00', '2026-03-02T23:59:59+08:00')).toEqual([
            ['2026-02-28T16:00', 0],
            ['2026-03-01T16:00', 1],
        ])
    })

    it('keeps months grouped in the selected time zone', () => {
        expect(fill(['2026-02-01T00:00:00+08:00'], 'month', 'Asia/Shanghai',
            '2026-01-15T00:00:00+08:00', '2026-02-10T23:59:59+08:00')).toEqual([
            ['2025-12-31T16:00', 0],
            ['2026-01-31T16:00', 1],
        ])
    })

    it('keeps days after a daylight saving transition', () => {
        expect(fill(['2026-03-09T00:00:00-04:00'], 'day', 'America/New_York',
            '2026-03-08T00:00:00-05:00', '2026-03-09T23:59:59-04:00')).toEqual([
            ['2026-03-08T05:00', 0],
            ['2026-03-09T04:00', 1],
        ])
    })

    it('keeps whole epoch hours when the time zone has a half-hour offset', () => {
        expect(fill(['2026-03-01T19:00:00Z'], 'hour', 'Asia/Kolkata',
            '2026-03-02T00:00:00+05:30', '2026-03-02T01:59:59+05:30')).toEqual([
            ['2026-03-01T19:00', 1],
            ['2026-03-01T20:00', 0],
        ])
    })
})
