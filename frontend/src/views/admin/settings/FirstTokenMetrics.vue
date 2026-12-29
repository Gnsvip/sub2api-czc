<template>
  <details class="min-w-0 border-b border-gray-100 pb-4 dark:border-dark-700" data-testid="first-token-metrics" @toggle="onToggle">
    <summary class="cursor-pointer text-sm font-medium text-gray-800 dark:text-gray-200">
      {{ label('title') }}
    </summary>
    <div class="mt-3 flex items-start justify-between gap-3">
      <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ label('hint') }}</p>
      <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="loading" @click="refresh">
        {{ loading ? t('common.loading') : t('common.refresh') }}
      </button>
    </div>
    <p v-if="failed" role="alert" class="mt-3 text-sm text-red-600">{{ label('loadFailed') }}</p>
    <div v-if="snapshot" class="mt-4 space-y-4 text-sm">
      <dl class="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-4">
        <div v-for="key in fields" :key="key" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ label(key) }}</dt>
          <dd class="mt-1 break-all font-semibold tabular-nums" :data-testid="'first-token-' + key">{{ format(snapshot.summary, key) }}</dd>
        </div>
      </dl>
      <h4 class="font-medium">{{ label('breakdown') }}</h4>
      <div class="max-h-72 overflow-auto rounded-lg border border-gray-100 dark:border-dark-700">
        <table class="min-w-full whitespace-nowrap text-left text-xs tabular-nums">
          <thead class="sticky top-0 bg-gray-50 dark:bg-dark-700">
            <tr>
              <th class="p-2">{{ label('target') }}</th>
              <th v-for="key in fields" :key="key" class="p-2 text-right">{{ label(key) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, i) in snapshot.breakdown" :key="i" class="border-t border-gray-100 dark:border-dark-700">
              <td class="p-2">{{ target(row) }}</td>
              <td v-for="key in fields" :key="key" class="p-2 text-right">{{ format(row, key) }}</td>
            </tr>
            <tr v-if="!snapshot.breakdown?.length"><td class="p-3" :colspan="fields.length + 1">{{ label('empty') }}</td></tr>
          </tbody>
        </table>
      </div>
      <h4 class="font-medium">{{ label('recent') }}</h4>
      <div class="max-h-96 space-y-2 overflow-y-auto">
        <p v-if="!snapshot.recent?.length" class="text-xs text-gray-500">{{ label('empty') }}</p>
        <details v-for="item in snapshot.recent" :key="item.attempt_id" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
          <summary class="cursor-pointer break-words text-xs">
            {{ formatDateTime(item.created_at) }} · {{ target(item) }}
            <span class="ml-1 font-medium">{{ status(item) }}</span>
          </summary>
          <dl class="mt-2 grid gap-1 text-xs">
            <div v-for="key in attemptFields" :key="key" class="flex flex-wrap justify-between gap-x-2">
              <dt class="text-gray-500 dark:text-gray-400">{{ label(key) }}</dt>
              <dd class="select-text break-all font-mono">{{ attemptValue(item, key) }}</dd>
            </div>
          </dl>
        </details>
      </div>
    </div>
  </details>
</template>

<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { FirstTokenAttempt, FirstTokenMetrics, FirstTokenStats } from '@/api/admin/settings'
import { formatDateTime } from '@/utils/format'

const { t } = useI18n()
const label = (key: string) => t('admin.settings.streamTimeout.metrics.' + key)
const snapshot = shallowRef<FirstTokenMetrics>()
const loading = ref(false)
const failed = ref(false)
const fields = [
  'attempts', 'timeouts', 'timeoutRate', 'consecutive_timeouts',
  'cancel_requested', 'cancel_confirmed', 'cancelRate', 'retries',
  'first_token_samples', 'p50_ms', 'p95_ms', 'p99_ms',
  'upstream_cost', 'local_cost', 'retry_cost', 'upstream_unbilled_cost',
  'upstream_completed_after_timeout', 'unknown_costs', 'upstream_confirmed', 'local_confirmed'
] as const
const attemptFields = ['request_id', 'upstream_request_id', 'attempt_id', 'first_token_ms', 'consecutive', 'canceled_reason', 'upstream_cost', 'local_cost'] as const

function target(item: FirstTokenStats | FirstTokenAttempt) {
  const protocol = item.transport === 'ws' ? 'WebSocket' : item.transport === 'http' ? 'HTTP' : '—'
  const requested = item.requested_model || item.model || '—'
  const models = requested === item.upstream_model ? requested : requested + ' → ' + (item.upstream_model || '—')
  return ['#' + item.account_id, protocol, models, item.effort || '—'].join(' · ')
}
function ratio(n: number, d: number) {
  return d > 0 ? (100 * n / d).toFixed(1) + '%' : '—'
}
function format(row: FirstTokenStats, key: typeof fields[number]) {
  if (key === 'timeoutRate') return ratio(row.timeouts, row.attempts)
  if (key === 'cancelRate') return ratio(row.cancel_confirmed, row.cancel_requested)
  const value = row[key]
  if (key.endsWith('_cost')) return value == null ? label('unknown') : '$' + value
  if (value == null) return '—'
  return value.toLocaleString() + (key.endsWith('_ms') ? ' ms' : '')
}
function status(item: FirstTokenAttempt) {
  const flags = ['not_sent', 'timed_out', 'cancel_requested', 'cancel_confirmed', 'retry'] as const
  const labels = flags.filter(key => item[key]).map(key => label(key))
  if (item.upstream_completed_after_timeout) labels.push(label('completedAfterTimeout'))
  else if (item.completed) labels.push(label('completed'))
  return labels.join(' · ')
}
function attemptValue(item: FirstTokenAttempt, key: typeof attemptFields[number]) {
  const value = item[key]
  if (key.endsWith('_cost')) return value == null ? label('unknown') : '$' + value
  if (value == null || value === '') return '—'
  return key === 'first_token_ms' ? value + ' ms' : value
}
function onToggle(event: Event) {
  if ((event.currentTarget as HTMLDetailsElement).open && !snapshot.value) void refresh()
}
async function refresh() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  try {
    snapshot.value = await adminAPI.settings.getFirstTokenMetrics()
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}
</script>
