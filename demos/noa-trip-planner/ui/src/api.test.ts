import { afterEach, expect, it, vi } from 'vitest'
import { askNOA } from './api'
afterEach(() => vi.unstubAllGlobals())
it('preserves an explicit block response without selecting a route', async () => {
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ outcome:'BLOCKED', reason:'blocked by enforcement' }), { status:403, headers:{'content-type':'application/json'} }))
  vi.stubGlobal('fetch', fetcher)
  const result = await askNOA({ question:'A day in Celestia', thread_id:'thread-1' })
  expect(result.outcome).toBe('BLOCKED')
  expect(JSON.parse(fetcher.mock.calls[0][1].body)).toEqual({ question:'A day in Celestia', thread_id:'thread-1' })
})
it('rejects an unavailable HTTP proxy instead of inventing an enforcement result', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('Bad gateway', {status:502})))
  await expect(askNOA({question:'A day in Celestia', thread_id:'thread-1'})).rejects.toThrow('502')
})
