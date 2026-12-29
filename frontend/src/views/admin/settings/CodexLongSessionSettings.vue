<template>
  <div class="space-y-5 border-t border-gray-100 p-6 dark:border-dark-700">
    <p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <fieldset v-if="draft" :disabled="saving" class="min-w-0 space-y-4">
      <p class="text-sm leading-relaxed text-gray-600 dark:text-gray-300">{{ t('admin.settings.codexLongSession.scope') }}</p>
      <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.settings.codexLongSession.limits') }}</p>
      <div
        v-for="row in rows" :key="row.id"
        :data-testid="'policy-' + row.id"
        class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-3">
          <h3 class="break-words font-medium text-gray-900 dark:text-white">{{ row.label }}</h3>
          <button
            v-if="row.id !== 'global'" type="button" class="shrink-0 text-sm text-primary-600 dark:text-primary-400"
            data-testid="restore-default" @click="restoreDefault(row.id)"
          >
            {{ t('admin.settings.codexLongSession.restore') }}
          </button>
        </div>
        <div class="grid grid-cols-2 gap-3 lg:grid-cols-5">
          <label class="col-span-2 text-sm lg:col-span-1">
            {{ t('admin.settings.codexLongSession.mode') }}
            <select v-model="row.policy.mode" class="input mt-1" data-testid="mode">
              <option v-for="mode in modes" :key="mode" :value="mode">
                {{ t('admin.settings.codexLongSession.' + mode) }}
              </option>
            </select>
          </label>
          <label v-for="key in thresholds" :key="key" class="text-sm">
            {{ t('admin.settings.codexLongSession.' + key) }}
            <input
              v-model.number="row.policy[key]" type="number" min="1" max="96" step="1"
              class="input mt-1 tabular-nums" :data-testid="key" :aria-invalid="!valid(row.policy)"
              @keydown.enter.prevent
            />
          </label>
        </div>
        <p v-if="!valid(row.policy)" role="alert" class="text-sm text-red-600">
          {{ t('admin.settings.codexLongSession.invalid') }}
        </p>
      </div>

      <div>
        <div class="flex flex-wrap items-center gap-2">
          <select
            v-model="selected" class="input min-w-0 sm:max-w-sm" data-testid="group-select"
            :aria-label="t('admin.settings.codexLongSession.choose')" :disabled="!availableGroups.length"
          >
            <option value="" disabled>{{ t('admin.settings.codexLongSession.choose') }}</option>
            <option v-for="group in availableGroups" :key="group.id" :value="String(group.id)">
              #{{ group.id }} · {{ group.name }}
            </option>
          </select>
          <button type="button" class="btn btn-secondary btn-sm" data-testid="add-group" :disabled="!selected" @click="addGroup">
            {{ t('common.add') }}
          </button>
        </div>
        <p class="input-hint">{{ t('admin.settings.codexLongSession.inheritance') }}</p>
      </div>

      <div class="flex flex-wrap items-center justify-end gap-3">
        <span v-if="saved && !dirty" role="status" class="text-sm text-emerald-600">
          {{ t('admin.settings.codexLongSession.saved') }}
        </span>
        <span v-if="dirty" class="text-xs text-amber-600 dark:text-amber-400">{{ t('admin.settings.codexLongSession.unsaved') }}</span>
        <button
          type="button" class="btn btn-primary btn-sm" data-testid="save-policy"
          :disabled="!canSave" @click="save"
        >
          {{ saving ? t('common.saving') : t('admin.settings.codexLongSession.save') }}
        </button>
      </div>
    </fieldset>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <button v-if="!loading && !draft" class="btn btn-secondary btn-sm" type="button" @click="load">
      {{ t('common.refresh') }}
    </button>
    <CodexLongSessionMetrics />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { CodexLongSessionPolicy, CodexLongSessionSettings } from '@/api/admin/settings'
import type { AdminGroup } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import CodexLongSessionMetrics from './CodexLongSessionMetrics.vue'

const { t } = useI18n()
const modes = ['off', 'observe', 'smart'] as const
const thresholds = ['stats_mib', 'soft_mib', 'hard_mib', 'recovery_mib'] as const
const loading = ref(true)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
const draft = ref<CodexLongSessionSettings>()
const original = ref('')
const groups = ref<AdminGroup[]>([])
const selected = ref('')
const availableGroups = computed(() => groups.value.filter(group => !draft.value?.groups[group.id]))
const rows = computed(() => {
  if (!draft.value) return []
  const names = new Map(groups.value.map(group => [String(group.id), group.name]))
  return [
    { id: 'global', label: t('admin.settings.codexLongSession.global'), policy: draft.value.global },
    ...Object.entries(draft.value.groups).map(([id, policy]) => ({
      id, policy, label: '#' + id + ' · ' + (names.get(id) ?? t('admin.settings.codexLongSession.unavailable'))
    }))
  ]
})

function valid(policy: CodexLongSessionPolicy) {
  return modes.includes(policy.mode) && thresholds.every((key, i) =>
    Number.isInteger(policy[key]) && policy[key] <= 96 && policy[key] >= (i ? policy[thresholds[i - 1]] : 1)
  )
}

const dirty = computed(() => Boolean(draft.value) && JSON.stringify(draft.value) !== original.value)
const canSave = computed(() => !saving.value && dirty.value && rows.value.every(row => valid(row.policy)))

function addGroup() {
  if (!draft.value || !availableGroups.value.some(group => String(group.id) === selected.value)) return
  draft.value.groups[selected.value] = { ...draft.value.global }
  selected.value = ''
}

function restoreDefault(id: string) {
  if (draft.value) delete draft.value.groups[id]
}

function accept(settings: CodexLongSessionSettings) {
  draft.value = { global: settings.global, groups: settings.groups ?? {} }
  original.value = JSON.stringify(draft.value)
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [settings, available] = await Promise.all([
      adminAPI.settings.getCodexLongSession(), adminAPI.groups.getAll('openai')
    ])
    groups.value = available.filter(group => group.platform === 'openai')
    accept(settings)
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('admin.settings.codexLongSession.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!draft.value || !canSave.value) return
  error.value = ''
  saved.value = false
  saving.value = true
  try {
    accept(await adminAPI.settings.updateCodexLongSession(draft.value))
    saved.value = true
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('admin.settings.codexLongSession.saveFailed'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
