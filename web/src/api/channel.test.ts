import { afterEach, describe, expect, it, vi } from 'vitest'
import { channelApi } from './channel'

vi.mock('./index', () => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), del: vi.fn() }))
vi.mock('@/store/auth', () => ({ useAuthStore: { getState: () => ({ token: null }) } }))

const run = async (chunks: Uint8Array[]) => {
    const body = new ReadableStream<Uint8Array>({
        start(controller) {
            chunks.forEach(chunk => controller.enqueue(chunk))
            controller.close()
        },
    })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(body)))

    const onResult = vi.fn()
    const onError = vi.fn()
    await new Promise<void>(resolve => {
        channelApi.testChannelPreviewAllStream(
            { type: 1, key: 'k', models: ['m'] },
            onResult,
            resolve,
            onError,
        )
    })
    expect(onError).not.toHaveBeenCalled()
    return onResult
}

describe('testChannelPreviewAllStream', () => {
    afterEach(() => {
        vi.unstubAllGlobals()
    })

    const result = { success: false, message: '模型不可用' }
    const bytes = new TextEncoder().encode(`data: ${JSON.stringify(result)}\n\ndata: [DONE]\n\n`)

    it('keeps a result that is split across two reads', async () => {
        const onResult = await run([bytes.slice(0, 20), bytes.slice(20)])

        expect(onResult).toHaveBeenCalledTimes(1)
        expect(onResult).toHaveBeenCalledWith(result)
    })

    it('handles a last line without a trailing newline', async () => {
        const onResult = await run([new TextEncoder().encode(`data: ${JSON.stringify(result)}`)])

        expect(onResult).toHaveBeenCalledTimes(1)
        expect(onResult).toHaveBeenCalledWith(result)
    })
})
