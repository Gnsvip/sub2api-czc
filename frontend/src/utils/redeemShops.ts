import type { CustomMenuItem } from '@/types'

// Preserve the admin-configured URL (including any shop-specific query), never append a site JWT.
export function redeemShop(item: CustomMenuItem) {
  if (item.visibility !== 'user' || item.page_slug) return
  try {
    const url = new URL(item.url)
    if (url.protocol !== 'https:' || url.port || url.username || url.password || !/^\/shop\/[^/]+\/?$/.test(url.pathname)) return
    if (url.hostname === 'wzyp.cn') return 'liandong'
    if (url.hostname === 'catfk.com') return 'yunmao'
  } catch { /* Custom markdown and other menu entries stay in the sidebar. */ }
}

export function redeemShops(items: CustomMenuItem[] = []) {
  return items.flatMap(item => {
    const kind = redeemShop(item)
    return kind ? [{ ...item, kind }] : []
  }).sort((a, b) => a.kind === b.kind ? a.sort_order - b.sort_order : a.kind === 'liandong' ? -1 : 1)
}
