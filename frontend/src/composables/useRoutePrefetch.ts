import type { Router } from 'vue-router'
import { preloadRouteLocale } from '@/i18n'

// These links are ordinary, internal, lazy views. Do not speculate on custom
// links, payment flows, or every page near the current route.
const targets = new Set([
  '/dashboard', '/keys', '/usage',
  '/admin/dashboard', '/admin/users', '/admin/accounts', '/admin/usage'
])

type Access = { isAuthenticated: boolean; isAdmin: boolean }
type Connection = { saveData?: boolean; effectiveType?: string }

export function useRoutePrefetch(router: Router, access: Access) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let active = ''
  const cancel = () => {
    clearTimeout(timer)
    active = ''
  }

  function schedule(path: string, event: Event) {
    if ('pointerType' in event && event.pointerType !== 'mouse') return
    if (path === active) return
    cancel()
    if (!targets.has(path)) return
    const connection = (navigator as Navigator & { connection?: Connection }).connection
    if (connection?.saveData || connection?.effectiveType?.endsWith('2g')) return

    active = path
    timer = setTimeout(() => {
      if (!access.isAuthenticated || path === router.currentRoute.value.path) return
      if (path.startsWith('/admin/') && !access.isAdmin) return
      const target = router.resolve(path)
      const component = target.matched[target.matched.length - 1]?.components?.default
      if (typeof component !== 'function') return
      // Only fetch code and text. Navigation, API calls and guards stay with the router.
      const load = component as () => Promise<unknown>
      void Promise.all([load(), preloadRouteLocale(target, access.isAdmin)]).catch(() => {
        active = ''
      })
    }, 90)
  }

  return { schedule, cancel }
}
