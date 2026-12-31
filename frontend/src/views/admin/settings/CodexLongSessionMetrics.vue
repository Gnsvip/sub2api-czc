<template>
  <details class="border-t border-gray-100 pt-4 dark:border-dark-700" data-testid="codex-metrics" @toggle="onToggle">
    <summary class="cursor-pointer font-medium text-gray-900 dark:text-white">
      {{ t('admin.settings.codexLongSession.metrics') }}
    </summary>
    <div class="mt-3 flex items-center justify-between gap-3">
      <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.settings.codexLongSession.metricHint') }}</p>
      <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="loading" @click="refresh">
        {{ loading ? t('common.loading') : t('common.refresh') }}
      </button>
    </div>
    <p v-if="failed" role="alert" class="mt-2 text-sm text-red-600">{{ t('admin.settings.codexLongSession.metricsFailed') }}</p>
    <div v-if="metrics" class="mt-4 grid gap-4 lg:grid-cols-2">
      <section v-for="(keys, name) in sections" :key="name" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-800" :class="{ 'lg:col-span-2': name === 'recovery' }">
        <h4 class="mb-3 text-sm font-medium text-gray-900 dark:text-white">
          {{ t('admin.settings.codexLongSession.' + name) }}
        </h4>
        <dl class="grid gap-y-2 text-sm" :class="{ 'lg:grid-cols-3 lg:gap-x-6': name === 'recovery' }">
          <div v-for="key in keys" :key="key" class="flex justify-between gap-2">
            <dt class="text-gray-600 dark:text-gray-400">{{ t('admin.settings.codexLongSession.' + key) }}</dt>
            <dd class="whitespace-nowrap tabular-nums" :data-testid="key">{{ format(key) }}</dd>
          </div>
        </dl>
        <p v-if="name === 'forwarding' || name === 'forwardQueue' || name === 'recovery'" class="mt-3 text-xs leading-relaxed text-gray-500 dark:text-gray-400">
          {{ t('admin.settings.codexLongSession.' + name + 'Hint') }}
        </p>
      </section>
      <section v-if="Object.keys(metrics.failures ?? {}).length" class="text-sm lg:col-span-2">
        <h4 class="font-medium">{{ t('admin.settings.codexLongSession.failures') }}</h4>
        <dl class="mt-2 flex flex-wrap gap-3">
          <div v-for="(count, reason) in metrics.failures" :key="reason" class="flex gap-2">
            <dt class="break-all text-gray-600 dark:text-gray-400">{{ failureLabel(reason) }}</dt>
            <dd class="tabular-nums">{{ count }}</dd>
          </div>
        </dl>
      </section>
    </div>
  </details>
</template>

<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { CodexLongSessionMetric, CodexLongSessionMetrics } from '@/api/admin/settings'
import { formatBytes } from '@/utils/format'

const { t } = useI18n()
const metrics = shallowRef<CodexLongSessionMetrics>()
const loading = ref(false)
const failed = ref(false)
type Metric = CodexLongSessionMetric | 'compact_rate'
const sections = {
  forwarding: [
    'forward_auto_mib', 'forward_inflight_bytes', 'forward_available_bytes',
    'forward_busy', 'forward_global_busy', 'forward_user_busy', 'forward_too_large'
  ],
  forwardQueue: [
    'forward_queue_depth', 'forward_waited', 'forward_admitted_after_wait',
    'forward_wait_timeout', 'forward_wait_canceled', 'forward_queue_full'
  ],
  recovery: ['recovery_admitted', 'recovery_busy', 'early_413'],
  traffic: ['requests', 'large_requests', 'soft_candidates', 'soft_hints', 'rejected_413', 'upstream_413', 'ws_rejected', 'duplicates', 'busy'],
  transfer: [
    'raw_bytes', 'decoded_bytes', 'ws_message_bytes', 'history_image_bytes',
    'history_images_reduced', 'history_images_saved_bytes', 'forwarded_bytes'
  ],
  timing: ['avg_read_ms', 'avg_decode_ms', 'avg_queue_ms', 'avg_upload_ms', 'avg_compress_ms', 'avg_first_ms'],
  compaction: ['compact_attempts', 'compact_success', 'compact_failed', 'compact_rate', 'compact_pairs', 'compact_before_bytes', 'compact_after_bytes'],
  compression: ['transfer_before_bytes', 'transfer_saved_bytes', 'transfer_compressed', 'transfer_415'],
  delta: ['delta_hit', 'delta_skip', 'delta_fallback', 'delta_failed', 'delta_saved_bytes']
} satisfies Record<string, Metric[]>

const sampleCounts = {
  avg_read_ms: 'read_samples', avg_decode_ms: 'decode_samples', avg_queue_ms: 'queue_samples',
  avg_upload_ms: 'upload_samples', avg_first_ms: 'first_samples', avg_compress_ms: 'compress_samples'
} as const

function failureLabel(reason: string) {
  const key = 'admin.settings.codexLongSession.reasons.' + reason
  const known = ['busy', 'duplicate', 'canceled', 'too_large', 'upstream_413', 'gateway', 'rejected', 'incomplete']
  return known.includes(reason) ? t(key) : reason
}

function format(key: Metric) {
  const data = metrics.value
  if (!data) return '—'
  if (key === 'compact_rate') {
    const completed = data.compact_success + data.compact_failed
    return completed ? (100 * data.compact_success / completed).toFixed(1) + '%' : '—'
  }
  const value = data[key]
  if (value === undefined || !Number.isFinite(value)) return '—'
  if ((key === 'compact_before_bytes' || key === 'compact_after_bytes') && !data.compact_pairs) return '—'
  if (key === 'forward_auto_mib') return value ? value.toLocaleString() + ' MiB' : t('admin.settings.codexLongSession.autoPaused')
  if (key === 'forward_inflight_bytes' || key === 'forward_available_bytes') {
    return (value / 1048576).toLocaleString(undefined, { maximumFractionDigits: 2 }) + ' MiB'
  }
  if (key.endsWith('_bytes')) return formatBytes(value)
  if (key in sampleCounts) {
    const count = data[sampleCounts[key as keyof typeof sampleCounts]]
    return count ? Math.round(value * 10) / 10 + ' ms · n=' + count.toLocaleString() : '—'
  }
  return value.toLocaleString()
}

function onToggle(event: Event) {
  if ((event.currentTarget as HTMLDetailsElement).open && !metrics.value) void refresh()
}

async function refresh() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  try {
    metrics.value = await adminAPI.settings.getCodexLongSessionMetrics()
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}
</script>
