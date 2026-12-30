import { sanitizeUrl } from '@/utils/url'
import { isUpstreamBrand } from '@/utils/whiteLabel'

export const DEFAULT_DOCUMENTATION_URL = '/guide'

interface GuideVisibility {
  publicSettingsLoaded: boolean
  whiteLabelEnabled: boolean
  whiteLabelCustomGuide: boolean
}

/** White-label links must not point at the bundled files or recursively open this page. */
function isSiteGuide(url: string): boolean {
  try {
    const parsed = new URL(url)
    const path = decodeURIComponent(parsed.pathname).replace(/[/\\]+/g, '/').toLowerCase()
    if (parsed.username || parsed.password || isUpstreamBrand(parsed.href)) return false
    if (/^\/guide-content(?:\/|$)/.test(path)) return false
    return parsed.origin !== window.location.origin || !/^\/guide\/?$/.test(path)
  } catch {
    return false
  }
}

/** Only a published local guide may replace missing or unsafe docs in white-label mode. */
export function resolveDocumentationUrl(configuredUrl?: string | null, site?: GuideVisibility): string {
  if (site && !site.publicSettingsLoaded) return ''
  const sanitized = sanitizeUrl(configuredUrl || '')
  if (!site?.whiteLabelEnabled) return sanitized || DEFAULT_DOCUMENTATION_URL
  if (sanitized && isSiteGuide(sanitized)) return sanitized
  return site.whiteLabelCustomGuide ? DEFAULT_DOCUMENTATION_URL : ''
}
