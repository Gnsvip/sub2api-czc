<template>
  <template v-if="token">
    <td v-for="column in columns" :key="column.label" class="amount" :data-label="column.label">
      <div v-for="(line, i) in column.lines" :key="i" class="price-line">
        <span v-if="line.label" class="caption" :title="tierHint">{{ line.label }}</span>
        <strong v-if="line.value != null">{{ yuan(line.value, scale) }}</strong>
        <span v-else class="caption">—</span>
        <small v-if="line.value != null"> / 1M tokens</small>
        <div v-if="!officialOnly && line.official != null" class="reference">
          {{ t('modelPlaza.table.officialPrice') }}
          <span :class="{ 'line-through': line.value != null && line.value * scale < line.official * referenceScale }">{{ yuan(line.official, referenceScale) }}</span>
        </div>
      </div>
    </td>
  </template>
  <td v-else :colspan="showCacheWrite ? 4 : 3" class="amount media" :data-label="perUnit">
    <div v-if="!officialOnly && media.length" class="flex flex-wrap gap-x-6 gap-y-2">
      <span v-for="(item, i) in media" :key="i">
        <span v-if="item.label" class="caption">{{ item.label }}</span>
        <strong>{{ yuan(item.price, rate * groupCny) }}</strong>
        <small>{{ perUnit }}</small>
      </span>
    </div>
    <span v-else class="caption">{{ officialOnly ? t('modelPlaza.noMediaReference') : '—' }}</span>
  </td>
  <td v-if="!officialOnly" class="amount savings" :data-label="t('modelPlaza.saved')">
    <span v-if="saved != null" class="inline-block whitespace-nowrap rounded-full bg-emerald-50 px-3 py-1 text-xs font-semibold text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300">{{ t('modelPlaza.savings', { value: saved }) }}</span>
    <span v-else class="caption">—</span>
  </td>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaModel } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import { BILLING_MODE_TOKEN } from '@/constants/channel'
import { priceRatio, yuan, groupCny, officialCny } from './plazaCurrency'

const props = defineProps<{
  model: PlazaModel
  rate: number
  paidTiers: UserPricingInterval[]
  referenceTiers: UserPricingInterval[]
  showCacheWrite: boolean
  contextStart?: number
  tierLabel: (tier: UserPricingInterval) => string
  tierHint: string
  perUnit: string
  officialOnly?: boolean
  peak?: boolean
}>()
const { t } = useI18n()
const referenceScale = officialCny * 1_000_000
const scale = computed(() => props.officialOnly ? referenceScale : groupCny * props.rate * 1_000_000)
const token = computed(() => !props.model.pricing || props.model.pricing.billing_mode === BILLING_MODE_TOKEN)
const activeTier = computed(() => {
  const tiers = props.officialOnly ? props.referenceTiers : props.paidTiers
  const start = props.contextStart ?? 0
  return tiers.find(iv => iv.min_tokens <= start && (iv.max_tokens == null || iv.max_tokens > start))
})
const saved = computed(() => {
  if (props.peak || props.officialOnly || !token.value) return
  if (props.paidTiers.length && !activeTier.value) return
  const ratio = priceRatio(props.model, props.rate)
  if (ratio == null || ratio >= 1) return
  const pct = Math.min(ratio > 0 ? 99 : 100, Math.round((1 - ratio) * 100))
  return pct || undefined
})

const media = computed(() => {
  const p = props.model.pricing
  const tiers = p?.intervals?.filter(iv => iv.per_request_price != null) ?? []
  if (tiers.length) return tiers.map(iv => ({ label: props.tierLabel(iv), price: iv.per_request_price }))
  return p?.per_request_price == null ? [] : [{ label: '', price: p.per_request_price }]
})

type Field = 'input_price' | 'output_price' | 'cache_write_price' | 'cache_write_1h_price' | 'cache_write_12h_price' | 'cache_read_price'
interface Line {
  label: string
  value?: number | null
  official?: number | null
}

const columns = computed(() => {
  const { model, officialOnly, paidTiers, referenceTiers } = props
  const tiers = officialOnly ? referenceTiers : paidTiers
  const base = officialOnly ? model.official_pricing : model.pricing
  const ref = model.official_pricing
  const iv = activeTier.value
  function lines(fields: Field[]): Line[] {
    if (tiers.length && !iv) return [{ label: '' }]
    // Only put a crossed-out reference under an equivalent context tier.
    const sameTier = iv && referenceTiers.length
      ? referenceTiers.find(other => other.min_tokens === iv.min_tokens && other.max_tokens === iv.max_tokens)
      : referenceTiers.length ? undefined : ref
    const level = iv && props.contextStart == null ? iv.tier_label || '' : ''
    const result: Line[] = []
    for (const field of fields) {
      const value = iv ? iv[field] : base?.[field]
      const official = officialOnly || model.long_context_basis === 'marginal' ? undefined : sameTier?.[field]
      if (value == null && official == null) continue
      const duration = field === 'cache_write_1h_price' ? '1h'
        : field === 'cache_write_12h_price' ? '12h'
          : field === 'cache_write_price' && fields.length > 1 ? '5m' : ''
      result.push({ label: [level, duration].filter(Boolean).join(' · '), value, official })
    }
    return result.length ? result : [{ label: level }]
  }
  return [
    { label: t('modelPlaza.inputPrice'), lines: lines(['input_price']) },
    { label: t('modelPlaza.outputPrice'), lines: lines(['output_price']) },
    ...(props.showCacheWrite ? [{ label: t('modelPlaza.cacheCreate'), lines: lines(['cache_write_price', 'cache_write_1h_price', 'cache_write_12h_price']) }] : []),
    { label: t('modelPlaza.cacheRead'), lines: lines(['cache_read_price']) }
  ]
})
</script>

<style scoped>
.amount {padding:14px 12px;vertical-align:middle;}
.price-line + .price-line {margin-top:8px;}
.amount strong {color:#087e70;font-size:15px;font-weight:650;}
.dark .amount strong {color:#60e3ca;}
.caption,.amount small,.reference {font-size:12px;color:#687788;}
.caption {margin-right:5px;}
.reference {margin-top:2px;}
.dark .caption,.dark .reference,.dark .amount small {color:#a1b1c3;}
@media (max-width:900px) {
  .amount {padding:6px 12px;overflow-wrap:anywhere;}
  .amount::before {display:block;content:attr(data-label);font-size:12px;margin-bottom:4px;color:#718096;}
  .amount small {font-size:10px;}
  .media,.savings {grid-column:span 2;}
  .savings {display:flex;align-items:baseline;gap:10px;}
}
</style>
