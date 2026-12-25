import type { Router } from 'vue-router'
import { preloadRouteLocale } from '@/i18n'

// Only ordinary, internal, lazy views. Never speculate on custom links or payment flows.
const dashboards: Record<string, string[]> = {
  '/dashboard': ['/keys', '/usage'],
  '/admin/dashboard': ['/admin/users', '/admin/accounts', '/admin/usage']
}
const targets = new Set([...Object.keys(dashboards), ...Object.values(dashboards).flat()])

type Access = { isAuthenticated: boolean; isAdmin: boolean; isSimpleMode?: boolean }
type Connection = { saveData?: boolean; effectiveType?: string }

export function useRoutePrefetch(router: Router, access: Access) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let active = ''
  const pending = new Set<string>()
  const cancel = () => {
    clearTimeout(timer)
    active = ''
  }

  function allowed(path: string) {
    if (!targets.has(path) || !access.isAuthenticated || document.hidden) return false
    if (path.startsWith('/admin/') && !access.isAdmin) return false
    if (access.isSimpleMode && (path === '/admin/users' || path === '/usage')) return false
    const connection = (navigator as Navigator & { connection?: Connection }).connection
    return !connection?.saveData && !connection?.effectiveType?.endsWith('2g')
  }

  async function preload(path: string) {
    if (pending.has(path) || path === router.currentRoute.value.path || !allowed(path)) return
    const target = router.resolve(path)
    const component = target.matched[target.matched.length - 1]?.components?.default
    if (typeof component !== 'function') return
    // Only fetch code and text. Navigation, API calls and guards stay with the router.
    const load = component as () => Promise<unknown>
    pending.add(path)
    try {
      // Start shared translations ahead of the first view's small dependencies.
      await Promise.all([preloadRouteLocale(target, access.isAdmin), load()])
    } catch {
      if (active === path) active = ''
    } finally {
      pending.delete(path)
    }
  }

  function schedule(path: string, event: Event) {
    if ('pointerType' in event && event.pointerType !== 'mouse') return
    if (path === active) return
    cancel()
    if (!allowed(path)) return
    active = path
    timer = setTimeout(() => { void preload(path) }, 90)
  }

  let frame: number | undefined
  let idle: number | undefined
  let delay: ReturnType<typeof setTimeout> | undefined
  function stopDashboard() {
    if (frame !== undefined) cancelAnimationFrame(frame)
    if (idle !== undefined) cancelIdleCallback(idle)
    clearTimeout(delay)
    frame = idle = undefined
  }

  // Invoked after the stats cards mount. Let the first frame paint, then start
  // one view per idle slot without serializing network round trips.
  function warmDashboard() {
    stopDashboard()
    const path = router.currentRoute.value.path
    const queue = dashboards[path]?.filter(allowed)
    if (!queue?.length) return
    function next() {
      idle = undefined
      if (router.currentRoute.value.path !== path || !allowed(path)) return
      const view = queue.shift()
      if (view) void preload(view)
      if (queue.length) delay = setTimeout(whenIdle, 90)
    }
    function whenIdle() {
      if (typeof requestIdleCallback === 'function') {
        idle = requestIdleCallback(next, { timeout: 500 })
      } else {
        delay = setTimeout(next, 32)
      }
    }
    frame = requestAnimationFrame(() => {
      frame = undefined
      whenIdle()
    })
  }

  return { schedule, cancel, warmDashboard, stopDashboard }
}
