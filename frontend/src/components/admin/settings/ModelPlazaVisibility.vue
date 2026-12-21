<template>
  <fieldset class="min-w-0 scroll-mt-36 scroll-mb-20 border-t border-gray-100 pt-4 dark:border-dark-700" data-test="plaza-visibility">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h3 class="text-sm font-medium text-gray-800 dark:text-gray-100">{{ t(base + 'visibleModels') }}</h3>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ customCount ? t(base + 'customGroups', { count: customCount }) : t(base + 'allGroups') }}
        </p>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" :aria-expanded="open" @click="toggle">
        {{ t(base + (open ? 'closeModels' : 'editModels')) }}
      </button>
    </div>
    <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(base + 'displayHint') }}</p>

    <div v-if="open" class="mt-3 space-y-3 rounded-xl border border-gray-200 p-3 text-sm dark:border-dark-600">
      <div class="flex flex-wrap items-center gap-2">
        <select v-if="groups.length" v-model="groupId" class="input min-w-0 flex-1 text-sm"
          :aria-label="t(base + 'selectGroup')" @change="query = ''">
          <optgroup v-for="section in groupOptions" :key="section.mode" :label="t(base + section.mode)">
            <option v-for="group in section.items" :key="group.id" :value="group.id">
              {{ group.name }} · #{{ group.id }}
            </option>
          </optgroup>
        </select>
        <button type="button" class="btn btn-secondary h-10 shrink-0 gap-1.5 px-3" :disabled="loading"
          :aria-label="t(base + 'reload')" :title="t(base + 'reload')" @click="load">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
          <span :class="{ 'hidden sm:inline': groups.length }">{{ loading ? t('common.loading') : t(base + 'reload') }}</span>
        </button>
      </div>
      <p v-if="failed" role="alert" class="text-red-600 dark:text-red-400">{{ t(base + 'catalogFailed') }}</p>
      <p v-else-if="!loading && !current" class="text-gray-500">{{ t(base + 'noGroups') }}</p>
      <template v-if="current && !failed && !loading">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="inline-flex flex-wrap gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-900">
            <button v-for="mode in ['automatic', 'manual']" :key="mode" type="button"
              class="rounded-md px-2.5 py-1.5 text-xs font-medium"
              :class="(mode === 'manual') === manual
                ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300'
                : 'text-gray-500 dark:text-gray-400'"
              :aria-pressed="(mode === 'manual') === manual" @click="setMode(mode === 'manual')">
              {{ t(base + mode) }}
            </button>
          </div>
          <span class="text-xs font-medium tabular-nums text-primary-700 dark:text-primary-300" aria-live="polite">
            {{ t(base + 'selectedModels', { selected: count, total: current.models.length }) }}
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-2 sm:gap-3">
          <input v-model="query" type="search" class="input min-w-0 basis-full text-sm sm:flex-1"
            :aria-label="t(base + 'searchModels')" :placeholder="t(base + 'searchModels')" @keydown.enter.prevent />
          <div class="flex w-full items-center justify-between gap-3 sm:w-auto">
            <button type="button" class="py-1 text-xs font-medium text-primary-700 disabled:opacity-50 dark:text-primary-300"
              :disabled="!filtered.length" @click="choose(filtered, true)">
              {{ t(base + (term ? 'selectResults' : 'selectAll')) }}
            </button>
            <button type="button" class="py-1 text-xs font-medium text-gray-600 disabled:opacity-50 dark:text-gray-300"
              :disabled="!filtered.length" @click="term ? choose(filtered, false) : clearGroup()">
              {{ t(base + (term ? 'clearResults' : 'clearAll')) }}
            </button>
          </div>
        </div>
        <div class="grid max-h-64 gap-1 overflow-y-auto overscroll-contain sm:grid-cols-2 xl:grid-cols-3">
          <label v-for="id in filtered" :key="id" class="flex min-w-0 cursor-pointer items-center gap-2 rounded-lg border px-3 py-2.5"
            :class="selected.has(id)
              ? 'border-primary-200 bg-primary-50/70 dark:border-primary-800 dark:bg-primary-900/20'
              : 'border-gray-100 dark:border-dark-700'">
            <input type="checkbox" class="h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 accent-primary-600 focus:ring-primary-500"
              :checked="selected.has(id)" @change="choose([id], !selected.has(id))" />
            <span class="min-w-0 font-mono text-xs text-gray-800 [overflow-wrap:anywhere] dark:text-gray-200">{{ id }}</span>
          </label>
          <p v-if="!filtered.length" class="col-span-full py-4 text-center text-xs text-gray-500">{{ t(base + 'noResults') }}</p>
        </div>
        <p v-if="!count" class="text-xs text-amber-700 dark:text-amber-300">{{ t(base + 'hiddenGroup') }}</p>
        <p v-if="selected.size > count" class="text-xs text-amber-700 dark:text-amber-300">
          {{ t(base + 'missingModels', { count: selected.size - count }) }}
        </p>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t(base + (manual ? 'manualHint' : 'automaticHint')) }}
        </p>
      </template>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { getModelPlazaCatalog, type PlazaCatalogGroup } from '@/api/admin/settings'

const { t } = useI18n()
const base = 'admin.settings.features.modelPlaza.'
const rules = defineModel<Record<string, string[]>>({ required: true })
const groups = ref<PlazaCatalogGroup[]>([])
const groupId = ref<number>()
const open = ref(false)
const loading = ref(false)
const failed = ref(false)
const query = ref('')
const term = computed(() => query.value.trim().toLowerCase())
const customCount = computed(() => Object.keys(rules.value).length)
const groupOptions = computed(() => [
  { mode: 'manual', items: groups.value.filter(group => rules.value[group.id] !== undefined) },
  { mode: 'automatic', items: groups.value.filter(group => rules.value[group.id] === undefined) }
].filter(section => section.items.length))
const current = computed(() => groups.value.find(group => group.id === groupId.value))
const manual = computed(() => !!current.value && rules.value[current.value.id] !== undefined)
const selected = computed(() => {
  const group = current.value
  return new Set(group ? rules.value[group.id] ?? group.models : [])
})
const count = computed(() => current.value?.models.filter(id => selected.value.has(id)).length ?? 0)
const filtered = computed(() => current.value?.models.filter(id => id.toLowerCase().includes(term.value)) ?? [])

let controller: AbortController | undefined
onUnmounted(() => controller?.abort())

async function load() {
  if (loading.value) return
  controller = new AbortController()
  loading.value = true
  failed.value = false
  try {
    const catalog = await getModelPlazaCatalog(controller.signal)
    groups.value = catalog
    if (!current.value) {
      groupId.value = groupOptions.value[0]?.items[0]?.id
      query.value = ''
    }
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

function toggle() {
  open.value = !open.value
  if (open.value && (!groups.value.length || failed.value)) void load()
}

function setMode(custom: boolean) {
  const group = current.value
  if (!group || custom === manual.value) return
  const updated = { ...rules.value }
  if (custom) updated[group.id] = [...group.models]
  else delete updated[group.id]
  rules.value = updated
}

function clearGroup() {
  if (current.value) rules.value = { ...rules.value, [current.value.id]: [] }
}

function choose(ids: string[], checked: boolean) {
  const group = current.value
  if (!group) return
  const next = new Set(selected.value)
  for (const id of ids) {
    if (checked) next.add(id)
    else next.delete(id)
  }
  rules.value = { ...rules.value, [group.id]: [...next] }
}
</script>
