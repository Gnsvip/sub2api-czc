import type { PublicSettings } from '@/types'

/** Only site presentation data is filtered. Never rewrite model traffic or credentials. */
export function isUpstreamBrand(value?: string | null): boolean {
  if (!value) return false
  return /aifxo|1038539305|806012241|\/guide-content|\/guide#support/i.test(value)
}

export function isWhiteLabel(settings?: Partial<PublicSettings> | null): boolean {
  return settings?.white_label_enabled === true
}

// An upgraded site may still have values copied from the original installation.
// Apply the same policy to injected settings and to the standalone public API.
// Never mutate the administrator's editable settings.
export function publicSiteSettings(settings: PublicSettings): PublicSettings {
  if (!isWhiteLabel(settings)) return settings
  const local = (value: string) => isUpstreamBrand(value) ? '' : value
  return {
    ...settings,
    site_name: local(settings.site_name)?.trim() || 'Sub2API',
    site_logo: settings.site_logo?.startsWith('data:image/') ? settings.site_logo : local(settings.site_logo),
    site_subtitle: local(settings.site_subtitle),
    api_base_url: local(settings.api_base_url),
    contact_info: (settings.contact_info || '').split('\n').filter(line => !isUpstreamBrand(line)).join('\n').trim(),
    doc_url: local(settings.doc_url),
    home_content: local(settings.home_content),
    custom_endpoints: (settings.custom_endpoints ?? []).filter(item =>
      ![item.name, item.endpoint, item.description].some(isUpstreamBrand)),
    custom_menu_items: (settings.custom_menu_items ?? []).filter(item =>
      ![item.label, item.url].some(isUpstreamBrand)),
  }
}
