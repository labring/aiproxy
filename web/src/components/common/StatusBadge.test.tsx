// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { StatusBadge } from './StatusBadge'

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string) => key }) }))
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

// The tooltip measures its arrow with an observer jsdom does not have.
class ResizeObserverStub implements ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
}

describe('StatusBadge', () => {
    let root: Root
    let container: HTMLDivElement

    beforeAll(() => {
        globalThis.ResizeObserver = ResizeObserverStub
    })
    beforeEach(() => {
        vi.useFakeTimers()
        container = document.createElement('div')
        document.body.append(container)
        root = createRoot(container)
    })
    afterEach(async () => {
        await act(async () => root.unmount())
        container.remove()
        vi.useRealTimers()
    })

    async function render(props: { enabled: boolean; reason?: string }) {
        await act(async () => root.render(<StatusBadge {...props} />))
    }

    it('has no reason to show for an enabled item or one disabled without a reason', async () => {
        await render({ enabled: true, reason: 'left over' })
        expect(container.textContent).toBe('token.enabled')
        expect(container.querySelector('[tabindex]')).toBeNull()

        await render({ enabled: false })
        expect(container.textContent).toBe('token.disabled')
        expect(container.querySelector('[tabindex]')).toBeNull()
    })

    it('shows the reason of a disabled item once it has the focus', async () => {
        await render({ enabled: false, reason: 'Auto-banned: IP 203.0.113.7 used 3 groups in an hour' })
        expect(container.textContent).toBe('token.disabled')

        await act(async () => {
            container.querySelector<HTMLElement>('[tabindex="0"]')!.focus()
            await vi.advanceTimersByTimeAsync(0)
        })
        expect(document.body.textContent).toContain('common.banReason')
        expect(document.body.textContent).toContain('Auto-banned: IP 203.0.113.7 used 3 groups in an hour')
    })
})
