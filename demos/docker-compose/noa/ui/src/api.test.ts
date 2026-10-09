import { afterEach, expect, it, vi } from 'vitest'
import { askNOA } from './api'
afterEach(() => vi.unstubAllGlobals())
it('preserves a real moderator refusal without inventing an enforcement outcome', async () => {
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ final_answer:'Cannot read restricted_schedule.txt.', messages:[], session_id:'s', communication_chain:[] }), { status:200, headers:{'content-type':'application/json'} }))
  vi.stubGlobal('fetch', fetcher)
  const result = await askNOA({ question:'A day in Celestia', thread_id:'thread-1' })
  expect(result.final_answer).toBe('Cannot read restricted_schedule.txt.')
  expect(result).not.toHaveProperty('outcome')
  expect(JSON.parse(fetcher.mock.calls[0][1].body)).toEqual({ question:'A day in Celestia', thread_id:'thread-1' })
})
it('rejects an unavailable HTTP proxy instead of inventing an enforcement result', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('Bad gateway', {status:502})))
  await expect(askNOA({question:'A day in Celestia', thread_id:'thread-1'})).rejects.toThrow('502')
})
