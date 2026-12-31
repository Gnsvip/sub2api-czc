<template>
  <section class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-700" data-testid="cc-switch-cache">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h4 class="font-medium text-gray-900 dark:text-white">{{ label('title') }}</h4>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ label('schedule') }}</p>
      </div>
      <div v-if="failed || !status?.enabled">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="sync()">
          {{ loading ? t('common.loading') : t('common.refresh') }}
        </button>
      </div>
      <div v-else class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || status.refreshing" @click="sync(false)">
          {{ label('check') }}
        </button>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || status.refreshing" @click="sync(true)">
          {{ label('redownload') }}
        </button>
      </div>
    </div>

    <div role="status" class="mt-2 text-xs">
      <p v-if="failed" class="text-amber-700 dark:text-amber-300">{{ label('unavailable') }}</p>
      <p v-else-if="status && !status.enabled">{{ label('inactive') }}</p>
      <template v-else-if="status">
        <p v-if="status.refreshing" class="text-primary-700 dark:text-primary-300">{{ label('refreshing') }}</p>
        <p v-else-if="status.failed" class="text-amber-700 dark:text-amber-300">{{ label('failed') }}</p>
        <p class="text-gray-500 dark:text-gray-400">
          {{ label('lastCheck') }} {{ status.checked_at ? formatDateTime(status.checked_at) : '—' }}
        </p>
      </template>
    </div>
    <details v-if="status?.enabled && !failed" class="mt-2 text-xs text-gray-700 dark:text-gray-200">
      <summary class="cursor-pointer font-medium">
        {{ t('admin.settings.site.ccSwitchCache.ready', { count: ready.length, total: files.length }) }}
        <span v-if="versions.length"> · {{ versions.join(' / ') }}</span>
      </summary>
      <dl class="mt-2 grid gap-1 sm:grid-cols-2 sm:gap-x-6">
        <div v-for="file in files" :key="file.label" class="flex flex-wrap justify-between gap-x-2 tabular-nums">
          <dt>{{ file.label }}</dt>
          <dd v-if="file.asset">v{{ file.asset.version }} · {{ formatBytes(file.asset.size, 1) }}</dd>
          <dd v-else class="text-gray-500 dark:text-gray-400">{{ label('missing') }}</dd>
        </div>
      </dl>
    </details>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { CCSwitchCacheStatus } from '@/api/admin/settings'
import { installerTargets } from '@/utils/ccswitchInstaller'
import { formatBytes, formatDateTime } from '@/utils/format'

const { t } = useI18n()
const label = (key: string) => t('admin.settings.site.ccSwitchCache.' + key)
const status = shallowRef<CCSwitchCacheStatus>()
const loading = ref(false)
const failed = ref(false)
const files = computed(() => Object.entries(installerTargets).map(([key, target]) => ({
  label: target.label,
  asset: status.value?.local?.[key]
})))
const ready = computed(() => files.value.flatMap(({ asset }) => asset ? ['v' + asset.version] : []))
const versions = computed(() => [...new Set(ready.value)])
const controller = new AbortController()
let poll: number | undefined
const firstCheckDeadline = Date.now() + 90_000

// A status read must never trigger another refresh. Only the two buttons send a POST.
async function sync(force?: boolean) {
  const { signal } = controller
  if (signal.aborted || loading.value) return
  loading.value = true
  try {
    const next = force === undefined
      ? await adminAPI.settings.getCCSwitchCache(signal)
      : await adminAPI.settings.refreshCCSwitchCache(force, signal)
    if (signal.aborted) return
    status.value = next
    failed.value = false
    // After the first save the scheduler may not have reached its next
    // one-minute tick. Keep the initial 0/5 view from going stale.
    if (next.enabled && next.refreshing) {
      poll = window.setTimeout(() => void sync(), 3000)
    } else if (next.enabled && !next.failed && !next.checked_at && Date.now() < firstCheckDeadline) {
      poll = window.setTimeout(() => void sync(), 10_000)
    }
  } catch {
    if (!signal.aborted) failed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => void sync())
onBeforeUnmount(() => {
  window.clearTimeout(poll)
  controller.abort()
})
</script>
