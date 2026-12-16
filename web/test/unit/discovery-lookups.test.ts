import { expect, it, vi } from 'vitest'
import { createGuardedFetch } from '~~/server/utils/discovery/netguard'
import { runScan } from '~~/server/utils/discovery/scan'
import { planScan } from '~~/server/utils/discovery/targets'

it('keeps abandoned lookups charged until the resolver finishes', async () => {
  const signals: AbortSignal[] = []
  const finish: Array<() => void> = []
  const fetch = createGuardedFetch({ resolve: (_host, _options, signal) => {
    signals.push(signal!)
    return new Promise(resolve => finish.push(() => resolve([])))
  } })
  try {
    for (let i = 0; i < 8; i++) {
      const ctrl = new AbortController()
      const result = fetch(`http://host${i}.invalid/`, { signal: ctrl.signal })
      ctrl.abort()
      await expect(result).rejects.toBeDefined()
    }
    expect(signals).toHaveLength(4)
    expect(signals.every(s => s.aborted)).toBe(true)
  } finally {
    for (const release of finish) release()
  }
})

it('shares negative lookups across ports within a scan only', async () => {
  const resolve = vi.fn(async () => [])
  const plan = planScan({ targets: ['host.invalid'], ports: [8001, 8002, 8003, 8004] })
  for (let i = 1; i <= 2; i++) {
    await runScan(plan, { resolve })
    expect(resolve).toHaveBeenCalledTimes(i)
  }
})

it('queues concurrent names without skipping hosts in a healthy scan', async () => {
  let seen = 0
  let peak = 0
  let active = 0
  const targets = Array.from({ length: 12 }, (_, i) => 'name' + i + '.invalid')
  await runScan(planScan({ targets, ports: [8001] }), { resolve: async () => {
    seen++
    peak = Math.max(peak, ++active)
    await new Promise(resolve => setTimeout(resolve, 10))
    active--
    return []
  } })
  expect(seen).toBe(12)
  expect(peak).toBe(4)
})
