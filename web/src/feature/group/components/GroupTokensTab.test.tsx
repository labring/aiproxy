// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it, vi } from 'vitest'
import { tokenApi } from '@/api/token'
import type { Token, TokensResponse } from '@/types/token'
import { GroupTokensTab } from './GroupTokensTab'

// The menu measures itself with an observer jsdom does not have.
class ResizeObserverStub implements ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
}

const renders = vi.hoisted(() => ({ count: 0 }))
vi.mock('@tanstack/react-table', async (importOriginal) => {
    const actual = await importOriginal<typeof import('@tanstack/react-table')>()
    return {
        ...actual,
        useReactTable: (options: Parameters<typeof actual.useReactTable>[0]) => {
            // Fail instead of hanging if TanStack's queued page reset triggers a render loop.
            if (++renders.count > 40) throw new Error('Table entered a render loop')
            return actual.useReactTable(options)
        },
    }
})
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/token', () => ({ tokenApi: { getGroupTokens: vi.fn(), updateTokenStatus: vi.fn() } }))
vi.mock('@/feature/monitor/runtime-hooks', () => ({ useGroupTokenMetrics: () => ({}) }))

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

it('settles on the empty state when a group has no API keys', async () => {
    vi.useFakeTimers()
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const container = document.createElement('div')
    const root = createRoot(container)
    renders.count = 0
    let resolveTokens!: (result: TokensResponse) => void
    const response = new Promise<TokensResponse>((resolve) => { resolveTokens = resolve })
    vi.mocked(tokenApi.getGroupTokens).mockReturnValue(response)

    function render() {
        return act(async () => root.render(
            <QueryClientProvider client={client}>
                <GroupTokensTab groupId="empty" />
            </QueryClientProvider>,
        ))
    }

    try {
        await render()
        await render()
        await act(async () => {
            resolveTokens({ tokens: [], total: 0 })
            await vi.advanceTimersByTimeAsync(0)
        })

        expect(tokenApi.getGroupTokens).toHaveBeenCalledExactlyOnceWith('empty', 1, 20, undefined)
        expect(container.textContent).toContain('common.noResult')
        expect(container.querySelector<HTMLButtonElement>('[aria-label="ui.nextPage"]')?.disabled).toBe(true)
    } finally {
        await act(async () => root.unmount())
        client.clear()
        vi.useRealTimers()
    }
})

const token: Token = {
    key: 'sk-test',
    name: 'key',
    group: 'group',
    subnets: null,
    models: null,
    status: 1,
    id: 7,
    quota: 0,
    used_amount: 0,
    request_count: 0,
    created_at: 0,
    expired_at: 0,
    accessed_at: 0,
    period_quota: 0,
    period_type: null,
    period_last_update_time: 0,
    period_last_update_amount: 0,
}

// The list arrives a tick after the component mounts.
async function settle() {
    await act(async () => { await new Promise((resolve) => { setTimeout(resolve, 0) }) })
}

async function choose(action: string) {
    await act(async () => {
        document.querySelector<HTMLButtonElement>('[aria-label="ui.actions"]')!
            .dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    })
    const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')]
        .find((candidate) => candidate.textContent?.includes(action))
    expect(item, action).toBeDefined()
    await act(async () => { item!.click() })
}

it('asks for a reason before it disables an API key, and sends the reason with the status', async () => {
    globalThis.ResizeObserver = ResizeObserverStub
    Element.prototype.scrollIntoView = () => {}
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)
    renders.count = 0
    vi.mocked(tokenApi.getGroupTokens).mockResolvedValue({ tokens: [token], total: 1 })
    vi.mocked(tokenApi.updateTokenStatus).mockImplementation(async () => {
        vi.mocked(tokenApi.getGroupTokens).mockResolvedValue({
            tokens: [{ ...token, status: 2, ban_reason: 'leaked key' }],
            total: 1,
        })
    })

    try {
        await act(async () => root.render(
            <QueryClientProvider client={client}>
                <GroupTokensTab groupId="group" />
            </QueryClientProvider>,
        ))
        await settle()

        await choose('token.disable')
        const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')
        expect(textarea, 'the reason dialog is open').not.toBeNull()
        expect(tokenApi.updateTokenStatus).not.toHaveBeenCalled()

        await act(async () => {
            Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(textarea, ' leaked key ')
            textarea!.dispatchEvent(new Event('input', { bubbles: true }))
        })
        await act(async () => {
            document.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
        })

        expect(tokenApi.updateTokenStatus).toHaveBeenCalledExactlyOnceWith(7, { status: 2, ban_reason: 'leaked key' })
        expect(document.querySelector('[role="dialog"]'), 'the dialog closes once the request went through').toBeNull()
        await settle()
        expect(container.querySelector('[tabindex="0"]'), 'the status badge offers the reason').not.toBeNull()

        // Enabling goes without a dialog.
        await choose('token.enable')
        expect(document.querySelector('[role="dialog"]')).toBeNull()
        expect(tokenApi.updateTokenStatus).toHaveBeenLastCalledWith(7, { status: 1 })
    } finally {
        await act(async () => root.unmount())
        client.clear()
        container.remove()
    }
})
