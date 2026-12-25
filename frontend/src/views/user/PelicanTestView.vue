<template>
  <AppLayout>
    <div v-if="pelican.visible" class="space-y-6">
      <div>
        <h1 class="text-2xl font-semibold text-gray-900 dark:text-gray-100 lg:hidden">{{ t('nav.pelicanTest') }}</h1>
        <p class="mt-2 max-w-3xl whitespace-pre-line text-sm leading-relaxed text-gray-500 dark:text-gray-400 lg:mt-0">{{ t('pelicanTest.subtitle') }}</p>
      </div>

      <div v-if="loading" class="flex justify-center py-16"><LoadingSpinner /></div>
      <p v-else-if="error" class="text-sm text-red-600" role="alert">{{ error }}</p>
      <p v-else-if="!items.length" class="rounded-2xl border border-dashed border-gray-200 p-10 text-center text-sm text-gray-400 dark:border-dark-700">{{ t('pelicanTest.empty') }}</p>
      <div v-else class="mx-auto flex max-w-5xl items-start justify-center gap-3 sm:gap-4">
        <div
          v-if="items.length > 1"
          class="flex max-h-[min(36rem,70vh)] w-[7.25rem] shrink-0 flex-col gap-1.5 overflow-y-auto sm:w-40"
        >
          <button
            v-for="row in items"
            :key="row.id"
            type="button"
            class="rounded-lg border px-2 py-1.5 text-left text-xs leading-snug"
            :class="selected?.id === row.id
              ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-900/30 dark:text-primary-200'
              : 'border-gray-200 text-gray-600 hover:border-gray-300 dark:border-dark-600 dark:text-gray-300'"
            @click="selectResult(row)"
          >
            {{ formatSlot(row.created_at) }}
            <span class="mt-1 block" :class="resultTone(row)">{{ resultLabel(row) }}</span>
          </button>
        </div>
        <!-- Limit width together with height on short screens so the stage stays 3:2. -->
        <article v-if="selected" class="relative min-w-0 max-w-[calc(112.5vh+2px)] flex-1 overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800">
          <span class="pointer-events-none absolute -right-9 top-6 z-10 w-36 rotate-45 py-1.5 text-center text-xs font-semibold text-white shadow-sm" :class="ribbonTone(selected)" data-testid="pelican-ribbon">{{ resultLabel(selected) }}</span>
          <!-- Reserve the requested 1200 × 800 canvas even while switching, loading or retrying. -->
          <div class="relative aspect-[3/2] max-h-[min(75vh,48rem)] w-full overflow-hidden" data-testid="pelican-stage">
            <PelicanAnimationPreview v-if="previewHTML || detailLoading" fill-container :html="previewHTML" :loading="detailLoading" :title="t('nav.pelicanTest')" />
            <div v-else-if="detailError" class="absolute inset-0 flex flex-col items-center justify-center gap-3" role="status">
              <p class="text-sm text-red-600">{{ detailError }}</p>
              <button type="button" class="btn btn-secondary" @click="selectResult(selected)">{{ t('pelicanTest.previewRetry') }}</button>
            </div>
            <p v-else class="absolute inset-0 flex items-center justify-center px-6 text-center text-sm text-gray-400">{{ isIncomplete(selected) ? t('pelicanTest.incompletePreview') : t('pelicanTest.htmlUnavailable') }}</p>
          </div>
          <p v-if="previewMessage(selected)" class="border-t border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-200" role="status">{{ previewMessage(selected) }}</p>
          <details class="border-t border-gray-100 p-4 dark:border-dark-700" data-testid="pelican-details">
            <summary class="cursor-pointer text-sm text-gray-500">{{ t('pelicanTest.details') }}</summary>
            <PelicanVisualAssessment v-if="selected.visual_judgement?.state !== 'unavailable'" :assessment="selected.visual_judgement" class="mt-4" />
            <dl class="grid grid-cols-2 gap-3 py-4 text-sm sm:grid-cols-4">
              <div>
                <dt class="text-xs text-gray-400">{{ t('pelicanTest.time') }}</dt>
                <dd class="mt-1 text-gray-800 dark:text-gray-100">{{ formatTime(selected.created_at) }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-400">{{ t('pelicanTest.group') }}</dt>
                <dd class="mt-1 text-gray-800 dark:text-gray-100">{{ selected.group_name || '—' }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-400">{{ t('pelicanTest.model') }}</dt>
                <dd class="mt-1 text-gray-800 dark:text-gray-100">{{ selected.model || 'gpt-6-astra' }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-400">{{ t('pelicanTest.reasoning') }}</dt>
                <dd class="mt-1 text-gray-800 dark:text-gray-100">{{ selected.reasoning_effort || 'low' }}</dd>
              </div>
            </dl>
            <div v-if="selected.prompt" class="border-t border-gray-100 px-4 py-4 dark:border-dark-700">
              <p class="text-xs text-gray-400">{{ t('pelicanTest.prompt') }}</p>
              <pre class="mt-2 whitespace-pre-wrap break-words text-sm leading-relaxed text-gray-700 dark:text-gray-200">{{ selected.prompt }}</pre>
            </div>
          </details>
        </article>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { usePelicanStore } from '@/stores/pelican'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import PelicanVisualAssessment from '@/components/common/PelicanVisualAssessment.vue'
import PelicanAnimationPreview from '@/components/common/PelicanAnimationPreview.vue'
import { pelicanTestsAPI, type PelicanTestItem } from '@/api/pelicanTests'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const pelican = usePelicanStore()
const loading = ref(true)
const error = ref('')
const items = ref<PelicanTestItem[]>([])
const selected = ref<PelicanTestItem | null>(null)
const previewHTML = ref('')
const detailLoading = ref(false)
const detailError = ref('')
const listController = new AbortController()
let detailController: AbortController | null = null
let selectionVersion = 0
let disposed = false
function clearRequests() {
  selectionVersion++
  listController.abort()
  detailController?.abort()
}
watch(() => pelican.visible, visible => {
  if (!visible) {
    clearRequests()
    items.value = []; selected.value = null; previewHTML.value = ''
    detailLoading.value = false; detailError.value = ''
  }
})
onBeforeUnmount(() => { disposed = true; clearRequests() })

function isVisibleResult(item: PelicanTestItem) {
  return !isIncomplete(item) && item.visual_judgement?.state !== 'anomalous'
}

function isNotFound(err: unknown) {
  const e = err as { status?: number; response?: { status?: number } } | null
  return (e?.response?.status ?? e?.status) === 404
}

function selectFirstVisible(refreshOnMissing: boolean) {
  const first = items.value.find(item => item.has_html ?? !!item.html) ?? items.value[0]
  if (first) void selectResult(first, refreshOnMissing)
  else {
    selected.value = null
    previewHTML.value = ''
  }
}

async function selectResult(row: PelicanTestItem, refreshOnMissing = true) {
  const version = ++selectionVersion
  detailController?.abort()
  selected.value = row
  detailLoading.value = false
  detailError.value = ''
  // Full records from older servers remain compatible. No animation cache:
  // every selection rechecks visibility, group membership and expiration.
  if (row.html || row.has_html === false) {
    previewHTML.value = row.html
    return
  }
  const controller = new AbortController()
  detailController = controller
  detailLoading.value = true
  try {
    const detail = await pelicanTestsAPI.detail(row.id, controller.signal)
    if (disposed || version !== selectionVersion || !pelican.visible) return
    if (!isVisibleResult(detail)) {
      // An older server can return a new judgement after the list was read.
      items.value = items.value.filter(item => item.id !== row.id)
      selectFirstVisible(refreshOnMissing)
      return
    }
    selected.value = detail
    previewHTML.value = detail.html
  } catch (err) {
    if (disposed || version !== selectionVersion || controller.signal.aborted || !pelican.visible) return
    previewHTML.value = ''
    if (refreshOnMissing && isNotFound(err)) {
      // Recheck the whole list once if a review or expiry hid this detail.
      selected.value = null
      items.value = []
      loading.value = true
      await loadResults(row.id)
      return
    }
    detailError.value = extractApiErrorMessage(err, t('pelicanTest.loadFailed'))
  } finally {
    if (!disposed && version === selectionVersion) detailLoading.value = false
  }
}

function resultLabel(item: PelicanTestItem) {
  if (isIncomplete(item)) return t('pelicanTest.incompleteLabel')
  if (item.visual_judgement?.state === 'passed') return t('pelicanTest.passed')
  if (item.visual_judgement?.state === 'unavailable') return t('pelicanTest.pendingScore')
  return t('pelicanTest.unscored')
}

function resultTone(item: PelicanTestItem) {
  if (item.visual_judgement?.state === 'passed') return 'text-emerald-700 dark:text-emerald-400'
  return 'text-gray-500'
}

function ribbonTone(item: PelicanTestItem) {
  if (isIncomplete(item) || item.visual_judgement?.state === 'unavailable') return 'bg-amber-600'
  if (item.visual_judgement?.state === 'passed') return 'bg-emerald-700'
  return 'bg-gray-500'
}

function isIncomplete(item: PelicanTestItem) {
  return !['completed', 'success'].includes(item.status) || item.preview_issue === 'incomplete'
}

function previewMessage(item: PelicanTestItem) {
  if (isIncomplete(item)) return t('pelicanTest.incompleteResult')
  if (item.preview_issue === 'scripts_removed') return t('pelicanTest.scriptsRemoved')
  return ''
}

function formatTime(value?: string | null) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleString(undefined, { timeZone: 'Asia/Shanghai', hourCycle: 'h23' }) : '—'
}

function formatSlot(value?: string | null) {
  if (!value) return '—'
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return '—'
  const parts = new Intl.DateTimeFormat('en', {
    timeZone: 'Asia/Shanghai', hourCycle: 'h23',
    month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit'
  }).formatToParts(date)
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find(item => item.type === type)?.value ?? ''
  return `${part('month')}-${part('day')} ${part('hour')}:${part('minute')}`
}

async function loadResults(missingID?: number) {
  try {
    const page = await pelicanTestsAPI.list(1, 33, true, listController.signal)
    if (disposed || listController.signal.aborted || !pelican.visible) return
    items.value = (page.items || []).filter(item => item.id !== missingID && isVisibleResult(item))
    selectFirstVisible(missingID === undefined)
  } catch (err) {
    if (disposed || listController.signal.aborted || !pelican.visible) return
    items.value = []; selected.value = null
    if (isNotFound(err)) pelican.setVisible(false)
    error.value = extractApiErrorMessage(err, t('pelicanTest.loadFailed'))
  } finally {
    loading.value = false
  }
}

onMounted(() => loadResults())
</script>
