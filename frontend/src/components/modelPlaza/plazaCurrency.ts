import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { BILLING_MODE_TOKEN } from '@/constants/channel'
import { formatScaled, resolveIntervalPrices } from '@/utils/pricing'

// Display rates only. The API and the account ledger continue to use their native units.
export const groupCny = 1
export const officialCny = 7

export function yuan(value: number | null | undefined, scale: number) {
  if (value == null || !Number.isFinite(value)) return '—'
  return formatScaled(value, scale).replace('$', '¥')
}

export function effectiveRate(group: ModelPlazaGroup) {
  return group.user_rate_multiplier ?? group.rate_multiplier
}

const prices = [
  'input_price', 'output_price', 'cache_write_price', 'cache_write_1h_price',
  'cache_write_12h_price', 'cache_read_price'
] as const

// A single saving must be true for every comparable price and context tier.
export function priceRatio(model: PlazaModel, rate: number): number | undefined {
  const p = model.pricing
  const o = model.official_pricing
  if (!p || !o || p.billing_mode !== BILLING_MODE_TOKEN || model.long_context_basis === 'marginal' ||
    Object.values(p.reasoning_effort_multipliers ?? {}).some(x => x > 0 && x !== 1)) return
  const paid = p.intervals?.length ? p.intervals.map(iv => resolveIntervalPrices(iv, p)) : [p]
  const official = o.intervals?.length ? o.intervals : [o]
  if (paid.length !== official.length) return
  let ratio: number | undefined
  for (let i = 0; i < paid.length; i++) {
    const a = paid[i]
    const b = official[i]
    if (('min_tokens' in a || 'min_tokens' in b) &&
      (!('min_tokens' in a && 'min_tokens' in b) || a.min_tokens !== b.min_tokens || a.max_tokens !== b.max_tokens)) return
    for (const key of prices) {
      const base = b[key]
      const price = a[key]
      if (base == null || price == null || (base === 0 && price === 0)) continue
      if (base <= 0 || price < 0) return
      const part = price * rate * groupCny / (base * officialCny)
      if (!Number.isFinite(part) || (ratio != null && Math.abs(part - ratio) > 1e-7)) return
      ratio = part
    }
  }
  return ratio
}

export function groupDiscount(group: ModelPlazaGroup) {
  if (group.peak_rate_enabled) return
  let ratio: number | undefined
  for (const model of group.models) {
    if (model.pricing?.billing_mode !== BILLING_MODE_TOKEN || !model.official_pricing) continue
    const part = priceRatio(model, model.rate_multiplier ?? effectiveRate(group))
    if (part == null || model.time_pricing?.periods?.length || (ratio != null && Math.abs(part - ratio) > 1e-7)) return
    ratio = part
  }
  if (ratio == null || ratio <= 0 || ratio >= 0.995) return
  return Math.max(0.1, Math.round(ratio * 100) / 10)
}
