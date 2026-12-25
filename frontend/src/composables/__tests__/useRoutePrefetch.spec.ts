import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Router } from 'vue-router'
import { useRoutePrefetch } from '../useRoutePrefetch'
import { preloadRouteLocale } from '@/i18n'

vi.mock('@/i18n', () => ({ preloadRouteLocale: vi.fn().mockResolvedValue([]) }))

const focus = new Event('focus')
const mouse = Object.assign(new Event('pointermove'), { pointerType: 'mouse' })
function fixture(isAdmin = true) {
  const access = { isAdmin, isAuthenticated: true }
  const load = vi.fn().mockResolvedValue({ default: {} })
  const resolve = vi.fn((path: string) => ({ path, matched: [{ components: { default: load } }] }))
  const router = { resolve, currentRoute: { value: { path: '/dashboard' } } } as unknown as Router
  return { access, load, resolve, ...useRoutePrefetch(router, access) }
}

describe('sidebar route intent', () => {
  beforeEach(() => { vi.useFakeTimers() })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it.each(['/admin/dashboard', '/admin/accounts', '/admin/users', '/admin/usage', '/keys', '/usage'])(
    'loads only the requested lazy module and translations for %s', async path => {
      const { load, schedule, resolve } = fixture(path.startsWith('/admin/'))
      await vi.advanceTimersByTimeAsync(2000)
      expect(resolve).not.toHaveBeenCalled()
      schedule(path, mouse)
      await vi.advanceTimersByTimeAsync(50)
      expect(load).not.toHaveBeenCalled()
      schedule(path, mouse)
      await vi.advanceTimersByTimeAsync(50)
      expect(resolve).toHaveBeenCalledWith(path)
      expect(resolve).toHaveBeenCalledTimes(1)
      expect(load).toHaveBeenCalledTimes(1)
      expect(preloadRouteLocale).toHaveBeenCalledWith(expect.objectContaining({ path }), path.startsWith('/admin/'))
    }
  )

  it.each(['/dashboard', '/admin/accounts', '/admin/users', '/admin/usage', '/purchase', '/other', 'https://example.test'])(
    'skips current, unauthorized or unrelated links for users: %s', async path => {
      const { schedule, resolve } = fixture(false)
      schedule(path, focus)
      await vi.runAllTimersAsync()
      expect(resolve).not.toHaveBeenCalled()
    }
  )

  it.each([{ saveData: true }, { effectiveType: '2g' }, { effectiveType: 'slow-2g' }])(
    'respects network preferences %o', async connection => {
      vi.stubGlobal('navigator', { connection })
      const { schedule, resolve } = fixture()
      schedule('/keys', focus)
      await vi.runAllTimersAsync()
      expect(resolve).not.toHaveBeenCalled()
    }
  )

  it('cancels on leave, skips touch events and rechecks login before loading', async () => {
    const { access, schedule, cancel, load } = fixture()
    schedule('/keys', mouse)
    cancel()
    await vi.runAllTimersAsync()
    schedule('/keys', Object.assign(new Event('pointermove'), { pointerType: 'touch' }))
    await vi.runAllTimersAsync()
    expect(load).not.toHaveBeenCalled()
    schedule('/admin/accounts', focus)
    access.isAuthenticated = false
    await vi.runAllTimersAsync()
    expect(load).not.toHaveBeenCalled()
  })

  it('respects keyboard focus changes and allows retry after a failed import', async () => {
    const { schedule, resolve, load } = fixture()
    load.mockRejectedValueOnce(new Error('offline'))
    schedule('/admin/accounts', focus)
    schedule('/admin/users', focus)
    await vi.runAllTimersAsync()
    expect(resolve).not.toHaveBeenCalledWith('/admin/accounts')
    schedule('/admin/users', focus)
    await vi.runAllTimersAsync()
    expect(load).toHaveBeenCalledTimes(2)
  })
})
