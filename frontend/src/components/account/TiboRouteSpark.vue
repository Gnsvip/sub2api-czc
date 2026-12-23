<template>
  <div class="flex flex-wrap items-center gap-1" :class="compact ? 'text-[10px] leading-4' : 'text-sm'">
    <button
      v-if="probeEnabled !== undefined"
      type="button"
      role="switch"
      data-testid="astra-probe-toggle"
      :aria-checked="probeEnabled"
      :aria-label="t('admin.accounts.openai.astraProbeToggle')"
      :title="cooldownTitle || t('admin.accounts.openai.astraProbeToggleDesc')"
      :disabled="probeSaving"
      class="relative inline-flex h-3.5 w-6 shrink-0 items-center rounded-full transition-colors disabled:cursor-wait disabled:opacity-50"
      :class="cooldownUntil ? 'bg-amber-500' : probeEnabled ? 'bg-emerald-500' : 'bg-gray-300 dark:bg-gray-600'"
      @click.stop="emit('toggle-probe')"
    >
      <span class="inline-block h-2.5 w-2.5 rounded-full bg-white transition-transform" :class="probeEnabled ? 'translate-x-3' : 'translate-x-0.5'" />
    </button>
    <span class="truncate font-medium text-gray-500 dark:text-gray-400" :title="model">{{ shortName }}</span>
    <span
      class="inline-flex items-center"
      :class="compact ? 'shrink-0 gap-px' : 'max-w-full flex-wrap gap-0.5'"
      :aria-label="sparkLabel"
    >
      <span
        v-for="(slot, index) in slots"
        :key="index"
        class="inline-block shrink-0 rounded-full"
        data-testid="tibo-dot"
        :data-verdict="slot?.verdict || 'empty'"
        :data-speed-status="slot?.alert?.status"
        :class="[compact ? 'h-1.5 w-1.5' : 'h-2 w-2', slotClass(slot)]"
        :title="slotTitle(slot)"
      />
    </span>
    <time
      v-if="cooldownUntil"
      :datetime="cooldownUntil"
      :title="cooldownTitle"
      class="whitespace-nowrap font-medium text-amber-700 dark:text-amber-400"
      data-testid="astra-probe-cooldown"
    >{{ t('admin.accounts.openai.astraProbeCooldown', { time: formatDateTime(cooldownUntil, { hour: '2-digit', minute: '2-digit', hour12: false }) }) }}</time>
    <time v-else-if="latestSampleAt" :datetime="latestSampleAt" :title="formatDateTime(latestSampleAt)" class="text-gray-400" data-testid="astra-probe-time">{{ formatDateTime(latestSampleAt, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }) }}</time>
    <span v-if="probeEnabled === false" class="text-gray-400" data-testid="astra-probe-disabled">{{ t('admin.accounts.openai.astraProbeDisabled') }}</span>
    <template v-if="probeEnabled !== undefined">
      <button type="button" data-testid="astra-probe-interval" class="text-blue-600 disabled:opacity-50" :disabled="probeSaving || probeRunning" :title="t('admin.accounts.openai.astraProbeInterval')" @click.stop="editingInterval = !editingInterval">{{ t('admin.accounts.openai.astraProbeMinutes', { minutes: probeIntervalMinutes }) }}</button>
      <button type="button" data-testid="astra-probe-run" class="text-blue-600 disabled:opacity-50" :disabled="probeSaving || probeRunning" @click.stop="emit('run-probe')">{{ t(probeRunning ? 'admin.accounts.openai.astraProbeRunning' : 'admin.accounts.openai.astraProbeRun') }}</button>
      <form v-if="editingInterval" class="flex w-full flex-wrap items-center gap-1" @submit.prevent="saveInterval">
        <input v-model.number="intervalDraft" class="input w-20 text-xs" data-testid="astra-probe-interval-input" type="number" min="1" max="1440" step="1" required :disabled="probeSaving || probeRunning" :aria-label="t('admin.accounts.openai.astraProbeInterval')" />
        <button type="submit" data-testid="astra-probe-interval-save" :disabled="probeSaving || probeRunning">{{ t('common.save') }}</button>
        <button type="button" data-testid="astra-probe-interval-default" :disabled="probeSaving || probeRunning" @click.stop="emit('set-interval', 0)">{{ t('admin.accounts.openai.astraProbeDefault') }}</button>
        <span class="w-full text-gray-400">{{ t('admin.accounts.openai.astraProbeIntervalHint') }}</span>
      </form>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountStreamAlert, TiboRouteVerdict } from '@/types'
import { formatDateTime } from '@/utils/format'

type ProbeSlot = { verdict: TiboRouteVerdict; at?: string; alert?: AccountStreamAlert }

const props = withDefaults(defineProps<{
  model: string
  verdict: string
  samples?: { verdict: TiboRouteVerdict; at?: string }[]
  probeAlerts?: Record<string, AccountStreamAlert>
  compact?: boolean
  probeEnabled?: boolean
  probeSaving?: boolean
  probeRunning?: boolean
  probeIntervalMinutes?: number
  lastSampleAt?: string
  degradedCooldownUntil?: string
}>(), {
  samples: () => [],
  compact: true,
  probeEnabled: undefined,
  probeSaving: false,
  probeRunning: false,
  probeIntervalMinutes: 5,
})

const emit = defineEmits<{ 'toggle-probe': []; 'run-probe': []; 'set-interval': [minutes: number] }>()

const editingInterval = ref(false)
const intervalDraft = ref(props.probeIntervalMinutes)
watch(() => props.probeIntervalMinutes, value => { intervalDraft.value = value })
function saveInterval() {
  if (Number.isInteger(intervalDraft.value) && intervalDraft.value >= 1 && intervalDraft.value <= 1440) emit('set-interval', intervalDraft.value)
}
const latestSampleAt = computed(() => {
  const times = [props.lastSampleAt, ...props.samples.map(sample => sample.at)]
    .filter((at): at is string => !!at && Number.isFinite(Date.parse(at)))
  return times.sort((a, b) => Date.parse(b) - Date.parse(a))[0]
})

const { t } = useI18n()
const cooldownUntil = ref<string>()
watch(() => [props.degradedCooldownUntil, props.probeEnabled] as const, ([until, enabled], _, onCleanup) => {
  const remaining = until ? Date.parse(until) - Date.now() : 0
  cooldownUntil.value = enabled && remaining > 0 ? until : undefined
  if (!cooldownUntil.value) return
  const timer = window.setTimeout(() => { cooldownUntil.value = undefined }, remaining)
  onCleanup(() => window.clearTimeout(timer))
}, { immediate: true })
const cooldownTitle = computed(() => {
  if (!cooldownUntil.value) return ''
  const hint = t('admin.accounts.openai.astraProbeCooldownHint', { time: formatDateTime(cooldownUntil.value) })
  return latestSampleAt.value
    ? hint + '\n' + t('admin.accounts.openai.codexTiboRouteCheckedAt', { time: formatDateTime(latestSampleAt.value) })
    : hint
})

const sampleLimit = 24

const shortName = computed(() => {
  if (props.model === 'gpt-6-astra') return 'astra'
  if (props.model === 'gpt-5.6-sol') return 'sol'
  return props.model
})

const slots = computed<(ProbeSlot | null)[]>(() => {
  const samples = (props.samples ?? []).filter((sample) => sample.verdict === 'healthy' || sample.verdict === 'degraded')
  const missing = Math.max(0, sampleLimit - samples.length)
  return [
    ...Array.from({ length: missing }, () => null),
    ...samples.slice(-sampleLimit).map(sample => ({
      ...sample,
      // The list and stats caches may be out of step. Match the full timestamp,
      // including sub-millisecond digits, and leave degraded probes untouched.
      alert: sample.verdict === 'healthy' && sample.at && Number.isFinite(Date.parse(sample.at))
        ? props.probeAlerts?.[sample.at] : undefined
    })),
  ]
})

const sparkLabel = computed(() => t('admin.accounts.openai.codexTiboRecentSamples'))

function slotClass(slot: ProbeSlot | null) {
  if (!slot) return 'bg-gray-200 dark:bg-gray-700'
  if (slot.verdict === 'degraded' || slot.alert?.status === 'mismatch') return 'bg-red-500'
  if (slot.alert?.status === 'suspected') return 'bg-orange-500'
  if (slot.alert?.status === 'slow') return 'bg-yellow-400'
  return 'bg-emerald-500'
}

function slotTitle(slot: ProbeSlot | null) {
  if (!slot) return t('admin.accounts.openai.codexTiboSampleEmpty')
  const label = t(`admin.accounts.openai.codexTiboRouteVerdict.${slot.verdict}`)
  const probe = slot.at ? `${label} · ${slot.at}` : label
  const alert = slot.alert
  if (!alert) return probe
  const status = t(`admin.accounts.streamHealth.${alert.status}`)
  const traffic = t('admin.accounts.streamHealth.probeWindow')
  const detail = alert.status === 'mismatch'
    ? `${status} ×${alert.mismatches}`
    : [
        status, alert.group_id ? `#${alert.group_id}` : null, alert.model, alert.transport,
        `${alert.baseline_tps.toFixed(1)} → ${alert.tps.toFixed(1)} tok/s ↓${Math.round((1 - alert.tps / alert.baseline_tps) * 100)}%`
      ].filter(Boolean).join(' · ')
  return `${traffic} · ${detail}\nAstra · ${probe}`
}
</script>
