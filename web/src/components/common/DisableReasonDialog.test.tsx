// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DisableReasonDialog } from './DisableReasonDialog'

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string) => key }) }))
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

describe('DisableReasonDialog', () => {
    let root: Root
    let container: HTMLDivElement
    const onClose = vi.fn()
    const onSubmit = vi.fn()

    beforeEach(() => {
        vi.useFakeTimers()
        vi.clearAllMocks()
        container = document.createElement('div')
        document.body.append(container)
        root = createRoot(container)
    })
    afterEach(async () => {
        await act(async () => root.unmount())
        container.remove()
        vi.useRealTimers()
    })

    async function render(submitting = false) {
        await act(async () => root.render(
            <DisableReasonDialog
                title="token.disableTitle"
                confirmText="token.disable"
                submitting={submitting}
                onSubmit={onSubmit}
                onClose={onClose}
            />,
        ))
    }
    async function changeReason(reason: string) {
        const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!
        await act(async () => {
            Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(textarea, reason)
            textarea.dispatchEvent(new Event('input', { bubbles: true }))
        })
    }
    async function submit() {
        await act(async () => {
            document.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
        })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    }
    async function pressEscape() {
        await act(async () => {
            document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
            await vi.advanceTimersByTimeAsync(0)
        })
    }

    it('submits the reason without the spaces around it', async () => {
        await render()
        await changeReason('  leaked key  ')
        await submit()
        expect(onSubmit).toHaveBeenCalledExactlyOnceWith('leaked key')
    })

    it('submits without a reason when none is given', async () => {
        await render()
        expect(document.querySelector<HTMLButtonElement>('[role="dialog"] button[type="submit"]')?.disabled).toBe(false)
        await submit()
        expect(onSubmit).toHaveBeenCalledExactlyOnceWith('')
    })

    it('takes no more characters than the API takes', async () => {
        await render()
        expect(document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')?.maxLength).toBe(255)
    })

    it('closes without submitting on cancel', async () => {
        await render()
        await act(async () => {
            document.querySelector<HTMLButtonElement>('[role="dialog"] button')!.click()
        })
        expect(onClose).toHaveBeenCalledOnce()
        expect(onSubmit).not.toHaveBeenCalled()
    })

    it('stays open while the request is on its way', async () => {
        await render(true)
        await submit()
        await pressEscape()
        expect(onSubmit).not.toHaveBeenCalled()
        expect(onClose).not.toHaveBeenCalled()

        // Escape closes it again once the request is over.
        await render(false)
        await pressEscape()
        expect(onClose).toHaveBeenCalledOnce()
    })
})
