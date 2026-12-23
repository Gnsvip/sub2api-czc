<template>
  <button
    ref="anchor"
    type="button"
    class="max-w-full shrink-0 truncate rounded px-1.5 text-[10px] font-medium leading-[15px] tabular-nums"
    :class="colors[health.status]"
    :aria-describedby="open ? tooltipId : undefined"
    :aria-expanded="open"
    data-testid="stream-health"
    :data-status="health.status"
    @mouseenter="open = true"
    @mouseleave="!pinned && close()"
    @focus="open = true"
    @blur="close"
    @click.stop="toggle"
  >
    {{ health.status === 'insufficient' && medianLabel ? medianLabel : label + speedSuffix }}
  </button>
  <Teleport to="body">
    <div
      v-if="open"
      :id="tooltipId"
      ref="tip"
      role="tooltip"
      :style="position"
      class="pointer-events-none fixed z-[99999] w-72 max-w-[calc(100vw-16px)] whitespace-normal break-words rounded-lg bg-gray-900 p-3 text-xs leading-relaxed text-white shadow-xl dark:bg-gray-800"
    >
      <div class="flex items-center justify-between gap-1">
        <strong>{{ label }}</strong>
        <time class="text-gray-300" :datetime="health.as_of">{{ formatDateTime(health.as_of) }}</time>
      </div>
      <div class="mt-1">{{ t('admin.accounts.streamHealth.overview', { n: health.requests, degraded: health.degraded }) }}</div>
      <div :class="{ 'text-amber-300': health.mismatches > 0 }">
        {{ t('admin.accounts.streamHealth.audit', { known: health.known_models, mismatch: health.mismatches, unknown: health.requests - health.known_models }) }}
      </div>
      <div v-if="health.timed" class="text-gray-300">
        <div v-if="medianLabel">{{ medianLabel }}</div>
        {{ t('admin.accounts.streamHealth.waits', { slow: health.slow_first, n: health.timed }) }}
        <span v-if="health.long_timed">{{ t('admin.accounts.streamHealth.longWaits', { slow: health.long_slow_first, n: health.long_timed }) }}</span>
      </div>
      <template v-if="health.samples">
        <div class="mt-2 border-t border-gray-600 pt-2 font-medium">
          {{ [health.group_id ? `#${health.group_id}` : null, health.model, health.effort, health.tier, health.transport].filter(Boolean).join(' · ') }}
        </div>
        <div class="text-gray-300">{{ t('admin.accounts.streamHealth.band', { input: health.input_band, output: health.output_band }) }}</div>
        <div class="mt-1 grid grid-cols-[1fr_auto_auto] gap-x-3 text-right tabular-nums">
          <span></span>
          <span>{{ t('admin.accounts.streamHealth.baseline') }}</span>
          <span>{{ t('admin.accounts.streamHealth.recent') }}</span>
          <span class="text-left">{{ t('admin.accounts.streamHealth.samples') }}</span>
          <span>{{ health.baseline_count }}</span><span>{{ health.samples }}</span>
          <span class="text-left">{{ t('admin.accounts.streamHealth.speed') }}</span>
          <span>{{ speed(health.baseline_tps) }}</span><span>{{ speed(health.tps) }}</span>
          <span class="text-left">{{ t('admin.accounts.streamHealth.first') }}</span>
          <span>{{ seconds(health.baseline_ms) }}</span><span>{{ seconds(health.first_token_ms) }}</span>
        </div>
      </template>
      <div class="mt-2 text-gray-300">{{ t('admin.accounts.streamHealth.hint') }}</div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch, watchPostEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountStreamHealth } from '@/types'
import { getTooltipPosition } from '@/utils/floatingPanel'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{ health: AccountStreamHealth }>()
const { t } = useI18n()
const colors = {
  normal: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
  slow: 'bg-yellow-100 text-yellow-800 dark:bg-yellow-900/40 dark:text-yellow-300',
  suspected: 'bg-orange-100 text-orange-800 dark:bg-orange-900/40 dark:text-orange-300',
  mismatch: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
  insufficient: 'bg-gray-100 text-gray-500 dark:bg-gray-800 dark:text-gray-400'
}
const label = computed(() => t(`admin.accounts.streamHealth.${props.health.status}`))
const speedSuffix = computed(() => {
  const { status, tps, baseline_tps: baseline } = props.health
  if (tps == null || status === 'mismatch' || status === 'insufficient') return ''
  const change = (status === 'slow' || status === 'suspected') && baseline
    ? ` ↓${Math.round((1 - tps / baseline) * 100)}%` : ''
  return ` ${Math.round(tps)} tok/s${change}`
})
const speed = (value: number | null) => value == null ? '—' : value.toFixed(1)
const seconds = (ms: number | null) => ms == null ? '—' : (ms / 1000).toFixed(2) + 's'

const medianLabel = computed(() => props.health.median_first_ms == null
  ? ''
  : t('admin.accounts.streamHealth.median') + ' ' + seconds(props.health.median_first_ms))

const tooltipId = useId()
const anchor = ref<HTMLElement>()
const tip = ref<HTMLElement>()
const position = ref({ left: '0px', top: '0px' })
const open = ref(false)
const pinned = ref(false)
function close() {
  pinned.value = false
  open.value = false
}
function toggle() {
  if (pinned.value) return close()
  pinned.value = true
  open.value = true
}
function outside(e: Event) {
  if (!anchor.value?.contains(e.target as Node)) close()
}
function escape(e: KeyboardEvent) {
  if (e.key === 'Escape') close()
}
function reposition() {
  if (!anchor.value || !tip.value) return
  const { top, left } = getTooltipPosition(anchor.value.getBoundingClientRect(), tip.value.getBoundingClientRect(),
    document.documentElement.clientWidth || window.innerWidth, window.innerHeight)
  position.value = { top: top + 'px', left: left + 'px' }
}
watch(() => props.health, () => { if (open.value) reposition() }, { flush: 'post' })
watchPostEffect(onCleanup => {
  if (!open.value) return
  reposition()
  document.addEventListener('pointerdown', outside, true)
  document.addEventListener('keydown', escape)
  window.addEventListener('resize', reposition)
  window.addEventListener('scroll', close, true)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside, true)
    document.removeEventListener('keydown', escape)
    window.removeEventListener('resize', reposition)
    window.removeEventListener('scroll', close, true)
  })
})
</script>
