<template>
  <section class="w-full min-w-0 rounded-xl bg-gray-50 p-3 text-xs dark:bg-dark-900" :aria-busy="loading">
    <div class="mb-2 flex items-center justify-between gap-2">
      <strong>{{ t('channelMonitorV2.settings.probeHistory') }}</strong>
      <button type="button" class="btn btn-ghost btn-sm" :disabled="loading" @click="load()">
        {{ t('channelMonitorV2.settings.probeRefresh') }}
      </button>
    </div>
    <div class="max-h-80 space-y-2 overflow-auto">
      <article v-for="round in rounds" :key="round.slot" class="rounded-lg bg-white p-3 dark:bg-dark-800">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 font-medium">
          <time :datetime="round.checked_at">{{ new Date(round.checked_at).toLocaleString() }}</time>
          <span class="break-all font-mono">{{ round.model }}</span>
          <span class="tabular-nums">{{ round.duration_ms }} ms</span>
          <span :class="stateColors[round.status]">{{ roundLabel(round) }}</span>
        </div>
        <ol v-if="round.attempts.length" class="mt-2 divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="(attempt, i) in round.attempts" :key="attempt.account_id" class="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5 tabular-nums">
            <span class="text-gray-400">{{ i + 1 }}.</span>
            <span>{{ t('channelMonitorV2.settings.probeAccount') }} #{{ attempt.account_id }}</span>
            <span class="break-all font-mono">{{ attempt.model }}</span>
            <span>{{ attempt.status_code ? 'HTTP ' + attempt.status_code : t('channelMonitorV2.settings.probeNoStatus') }}</span>
            <span>{{ attempt.duration_ms }} ms</span>
            <span :class="attempt.reason ? 'text-red-600 dark:text-red-400' : stateColors.healthy">
              {{ attempt.reason ? t('channelMonitorV2.errorCategories.' + attempt.reason) : t('channelMonitorV2.settings.probePassed') }}
            </span>
            <time v-if="attempt.cooldown_until" :datetime="attempt.cooldown_until" class="text-gray-500 dark:text-gray-400">
              {{ t('channelMonitorV2.settings.probeCooldown', { time: new Date(attempt.cooldown_until).toLocaleString() }) }}
            </time>
          </li>
        </ol>
        <p v-else class="mt-2 text-gray-500">{{ t('channelMonitorV2.settings.probeLegacy') }}</p>
      </article>
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-400">{{ t('channelMonitorV2.detailLoadFailed') }}</p>
      <p v-else-if="loading">{{ t('channelMonitorV2.settings.loading') }}</p>
      <p v-else-if="!rounds.length">{{ t('channelMonitorV2.settings.probeEmpty') }}</p>
      <button v-if="hasMore" type="button" class="btn btn-ghost btn-sm" :disabled="loading" @click="load(rounds[rounds.length - 1]?.slot)">
        {{ t('channelMonitorV2.settings.probeOlder') }}
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getIdleProbes, type MonitorProbeRound } from '@/api/channelMonitorV2'

const props = defineProps<{ groupId: number }>()
const { t } = useI18n()
const rounds = ref<MonitorProbeRound[]>([])
const loading = ref(false)
const hasMore = ref(false)
const error = ref(false)
const stateColors = {
  healthy: 'text-emerald-600 dark:text-emerald-400',
  warning: 'text-amber-600 dark:text-amber-400',
  critical: 'text-red-600 dark:text-red-400',
  incomplete: 'text-gray-500 dark:text-gray-400',
}

function roundLabel(round: MonitorProbeRound) {
  if (round.status === 'incomplete') return t('channelMonitorV2.settings.probeInterrupted')
  if (round.consecutive_failures) return t('channelMonitorV2.settings.probeFailed', { count: round.consecutive_failures })
  if (round.status === 'warning') return t('channelMonitorV2.settings.probeSlow')
  return t(round.attempts.length > 1 ? 'channelMonitorV2.settings.probeRecovered' : 'channelMonitorV2.settings.probePassed')
}

async function load(before?: string) {
  if (loading.value) return
  loading.value = true
  error.value = false
  try {
    const data = await getIdleProbes(props.groupId, before)
    rounds.value = before ? [...rounds.value, ...data] : data
    hasMore.value = data.length === 20
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => load())
</script>
