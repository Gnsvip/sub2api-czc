import type { Plugin } from 'vite'
import en from './src/i18n/locales/en'
import zh from './src/i18n/locales/zh'

// Keep one translation source for editors and completeness checks. Partition
// its leaves at build time, so a shared label never imports the admin catalog.
type Messages = { [key: string]: string | Messages }
type Pack = 'common' | 'home' | 'auth' | 'user' | 'staff' | 'admin'
function destination(path: string): Pack {
  if (/^(common|dates|errors|announcements|appearance|stepUp)\./.test(path)) return 'common'
  if (path.startsWith('home.')) return /^home\.(docs|footer|login|registerNow|switchToDark|switchToLight|viewDocs)\b/.test(path) ? 'common' : 'home'
  if (path === 'auth.signUp' || path === 'profile.totp.loginFailed' || path === 'profile.authBindings.bindSuccess' ||
      path === 'adminCompliance.title') return 'common'
  if (/^(auth|legal)\./.test(path)) return 'auth'
  // Shared labels used by user usage charts, filters, order details and AppHeader.
  if (/^admin\.(dashboard\.|usage\.(all|group|billing)|users\.(roles\.|columnSettings|daysRemaining|expired|groups)|groups\.rate)/.test(path)) return 'user'
  if (/^payment\.admin\.(orderDetail|subscriptionOrder|balanceOrder|paidAt|refundAmount|colUser)$/.test(path)) return 'user'
  if (path === 'admin.redeem.userPrefix') return 'user'
  if (/^(adminCompliance|onboarding\.admin)\./.test(path)) return 'staff'
  if (/^(admin|adminAccessKeys|payment\.admin|channelMonitorV2\.(settings|admin))\./.test(path)) return 'admin'
  return 'user'
}

function split(messages: Messages, prefix = ''): Partial<Record<Pack, Messages>> {
  const packs: Partial<Record<Pack, Messages>> = {}
  for (const [key, value] of Object.entries(messages)) {
    const path = prefix + key
    if (typeof value === 'string') {
      const pack = packs[destination(path)] ??= {}
      pack[key] = value
    } else {
      const children = split(value, path + '.')
      for (const name of Object.keys(children) as Pack[]) {
        const pack = packs[name] ??= {}
        pack[key] = children[name]!
      }
    }
  }
  return packs
}

export function localePacks(): Plugin {
  const modules = new Map<string, string>()
  for (const [locale, messages] of Object.entries({ en, zh })) {
    for (const [name, pack] of Object.entries(split(messages))) {
      modules.set('virtual:lang-' + locale + '-' + name, 'export default ' + JSON.stringify(pack))
    }
  }
  return {
    name: 'route-locale-packs',
    resolveId(id) { if (modules.has(id)) return '\0' + id },
    load(id) { if (id.startsWith('\0virtual:lang-')) return modules.get(id.slice(1)) },
  }
}
