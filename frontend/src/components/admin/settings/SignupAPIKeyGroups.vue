<template>
  <section class="min-w-0 space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700">
    <div class="flex items-center justify-between gap-4">
      <div>
        <label for="signup-api-key-enabled" class="font-medium text-gray-900 dark:text-white">
          {{ t('admin.settings.defaults.signupKeys') }}
        </label>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('admin.settings.defaults.signupKeysHint') }}
        </p>
      </div>
      <Toggle id="signup-api-key-enabled" v-model="enabled" :disabled="!enabled && state !== 'ready'" />
    </div>
    <div v-if="state === 'error'" role="alert" class="flex items-center gap-3 text-sm text-red-600 dark:text-red-400">
      {{ t('admin.users.failedToLoadGroups') }}
      <button type="button" class="btn btn-secondary btn-sm" data-testid="signup-api-key-retry" @click="$emit('retry')">
        {{ t('common.refresh') }}
      </button>
    </div>
    <p v-else-if="state === 'loading'" class="text-sm text-gray-500" role="status">{{ t('common.loading') }}</p>
    <fieldset v-else-if="enabled" class="min-w-0 space-y-2" data-testid="signup-api-key-groups">
      <legend class="text-sm font-medium text-gray-700 dark:text-gray-300">
        {{ t('admin.settings.defaults.signupKeysGroups') }}
        <span class="font-normal text-gray-500" aria-live="polite">
          {{ t('common.selectedCount', { count: selected.length - unavailable.length }) }}
        </span>
      </legend>
      <p class="text-xs leading-5 text-amber-700 dark:text-amber-300">
        {{ t('admin.settings.defaults.signupKeysAccess') }}
      </p>
      <input v-if="active.length > 6" v-model="query" type="search" class="input text-sm"
        :aria-label="t('admin.settings.defaults.signupKeysSearch')"
        :placeholder="t('admin.settings.defaults.signupKeysSearch')" @keydown.enter.prevent />
      <div class="grid max-h-64 gap-2 overflow-y-auto overscroll-contain sm:grid-cols-2 xl:grid-cols-3">
        <label v-for="group in filtered" :key="group.id"
          class="flex min-w-0 cursor-pointer items-center gap-2 rounded-lg border px-3 py-2"
          :class="selected.includes(group.id)
            ? 'border-primary-300 bg-primary-50 dark:border-primary-800 dark:bg-primary-900/20'
            : 'border-gray-200 dark:border-dark-600'">
          <input v-model="selected" type="checkbox" :value="group.id"
            class="h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
          <GroupBadge class="min-w-0" :name="group.name" :platform="group.platform" :truncate="false"
            :subscription-type="group.subscription_type" :rate-multiplier="group.rate_multiplier" />
          <span v-if="group.is_exclusive && group.subscription_type !== 'subscription'"
            class="shrink-0 text-xs text-amber-700 dark:text-amber-300">{{ t('admin.groups.exclusive') }}</span>
          <span class="ml-auto shrink-0 text-xs text-gray-500 dark:text-gray-400">#{{ group.id }}</span>
        </label>
        <p v-if="!filtered.length" class="col-span-full py-2 text-center text-sm text-gray-500">
          {{ t(active.length ? 'common.noOptionsFound' : 'common.noGroupsAvailable') }}
        </p>
      </div>
      <div v-for="id in unavailable" :key="id"
        class="flex items-center gap-2 text-xs text-amber-700 dark:text-amber-300">
        {{ t('admin.settings.defaults.signupKeysUnavailable', { id }) }}
        <button type="button" class="shrink-0 underline" @click="selected = selected.filter(value => value !== id)">
          {{ t('common.remove') }}
        </button>
      </div>
    </fieldset>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import GroupBadge from '@/components/common/GroupBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import type { AdminGroup } from '@/types'

const { t } = useI18n()
const props = defineProps<{ groups: AdminGroup[]; state: 'loading' | 'ready' | 'error' }>()
defineEmits<{ retry: [] }>()
const enabled = defineModel<boolean>('enabled', { required: true })
const selected = defineModel<number[]>({ required: true })
const query = ref('')
const active = computed(() => props.groups.filter(group => group.status === 'active'))
const unavailable = computed(() => {
  const available = new Set(active.value.map(group => group.id))
  return selected.value.filter(id => !available.has(id))
})
const filtered = computed(() => {
  const term = query.value.trim().toLowerCase()
  return active.value.filter(group => group.name.toLowerCase().includes(term) || String(group.id).includes(term))
})
</script>
