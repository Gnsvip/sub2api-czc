import { createI18n } from 'vue-i18n'
import type { Router, RouteLocationNormalized } from 'vue-router'

type LocaleCode = 'en' | 'zh'

type LocaleMessages = Record<string, any>

const LOCALE_KEY = 'sub2api_locale'
const DEFAULT_LOCALE: LocaleCode = 'en'

type Pack = 'common' | 'home' | 'auth' | 'user' | 'staff' | 'admin'
type Loader = () => Promise<{ default: LocaleMessages }>
const localeLoaders: Record<LocaleCode, Record<Pack, Loader>> = {
  en: {
    common: () => import('virtual:lang-en-common'),
    home: () => import('virtual:lang-en-home'),
    auth: () => import('virtual:lang-en-auth'),
    user: () => import('virtual:lang-en-user'),
    staff: () => import('virtual:lang-en-staff'),
    admin: () => import('virtual:lang-en-admin')
  },
  zh: {
    common: () => import('virtual:lang-zh-common'),
    home: () => import('virtual:lang-zh-home'),
    auth: () => import('virtual:lang-zh-auth'),
    user: () => import('virtual:lang-zh-user'),
    staff: () => import('virtual:lang-zh-staff'),
    admin: () => import('virtual:lang-zh-admin')
  }
}

function isLocaleCode(value: string): value is LocaleCode {
  return value === 'en' || value === 'zh'
}

function getDefaultLocale(): LocaleCode {
  const saved = localStorage.getItem(LOCALE_KEY)
  if (saved && isLocaleCode(saved)) {
    return saved
  }

  const browserLang = navigator.language.toLowerCase()
  if (browserLang.startsWith('zh')) {
    return 'zh'
  }

  return DEFAULT_LOCALE
}

export const i18n = createI18n({
  legacy: false,
  locale: getDefaultLocale(),
  fallbackLocale: DEFAULT_LOCALE,
  messages: {},
  // 禁用 HTML 消息警告 - 引导步骤使用富文本内容（driver.js 支持 HTML）
  // 这些内容是内部定义的，不存在 XSS 风险
  warnHtmlMessage: false
})

const loads = new Map<string, Promise<void>>()
function ensure(locale: LocaleCode, packs: Pack[]) {
  return Promise.all(packs.map(pack => {
    const key = locale + '-' + pack
    let loading = loads.get(key)
    if (!loading) {
      loading = localeLoaders[locale][pack]().then(messages => {
        i18n.global.mergeLocaleMessage(locale, messages.default)
      }).catch(error => {
        loads.delete(key)
        throw error
      })
      loads.set(key, loading)
    }
    return loading
  }))
}

let active: Pack[] = ['common']
let pending: Pack[] | undefined
let switchId = 0

// router.resolve() can return null for an unnamed match before navigation.
type PackTarget = Pick<RouteLocationNormalized, 'path' | 'meta'> & {
  name?: RouteLocationNormalized['name'] | null
}
function routePacks(to: PackTarget, isAdmin: boolean): Pack[] {
  const packs: Pack[] = ['common']
  if (isAdmin) packs.push('staff')
  if (to.name === 'Home') packs.push('home')
  else if (to.name === 'Guide') return packs
  else if (/^\/(login|register|forgot-password|reset-password|email-verify|legal|auth)(\/|$)/.test(to.path)) {
    packs.push('auth')
  } else {
    packs.push('user')
    if (to.name !== 'AdminDashboard' && to.name !== 'Dashboard') packs.push('auth')
    if (to.meta.requiresAdmin && isAdmin && to.name !== 'AdminDashboard') packs.push('admin')
  }
  return packs
}

export function preloadRouteLocale(to: PackTarget, isAdmin: boolean) {
  return ensure(getLocale(), routePacks(to, isAdmin))
}

// Registered after the permission guards. Start translations alongside the
// matched component and commit both together, keeping the previous view alive.
export function initI18n(router: Router, isAdmin: () => boolean) {
  document.documentElement.lang = getLocale()
  const routes = new WeakMap<RouteLocationNormalized, Pack[]>()
  router.beforeEach(to => {
    const packs = routePacks(to, isAdmin())
    routes.set(to, packs)
    pending = packs
    // beforeResolve retries a failed speculative fetch via the normal router error path.
    void ensure(getLocale(), packs).catch(() => {})
  })
  router.beforeResolve(async to => {
    const packs = routes.get(to)!
    let locale: LocaleCode
    do {
      locale = getLocale()
      await ensure(locale, packs)
    } while (locale !== getLocale())
  })
  router.afterEach((to, _from, failure) => {
    const packs = routes.get(to)
    if (!failure && packs) active = packs
    if (pending === packs) pending = undefined
  })
  router.onError((_error, to) => {
    if (pending === routes.get(to)) pending = undefined
  })
}

export async function setLocale(locale: string): Promise<void> {
  if (!isLocaleCode(locale)) {
    return
  }

  const id = ++switchId
  let current, next
  do {
    current = active
    next = pending
    await ensure(locale, [...current, ...(next ?? [])])
  } while (current !== active || next !== pending)
  if (id !== switchId) return
  i18n.global.locale.value = locale
  localStorage.setItem(LOCALE_KEY, locale)
  document.documentElement.setAttribute('lang', locale)
}

export function getLocale(): LocaleCode {
  const current = i18n.global.locale.value
  return isLocaleCode(current) ? current : DEFAULT_LOCALE
}

export const availableLocales = [
  { code: 'en', name: 'English', flag: '🇺🇸' },
  { code: 'zh', name: '中文', flag: '🇨🇳' }
] as const

export default i18n
