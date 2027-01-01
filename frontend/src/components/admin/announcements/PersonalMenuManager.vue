<template>
  <section class="space-y-4" :aria-label="t('admin.announcements.menuTab')" :aria-busy="busy">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="min-w-0 text-sm text-gray-600 dark:text-dark-300">
        {{ t('admin.personalMenu.description') }}
      </p>
      <div class="flex shrink-0 items-center gap-2">
        <button
          class="btn btn-secondary"
          :title="t('common.refresh')"
          :aria-label="t('common.refresh')"
          :disabled="busy"
          @click="load"
        >
          <Icon name="refresh" :class="{ 'animate-spin': busy }" />
        </button>
        <button class="btn btn-primary" :disabled="busy" @click="editor = { item: null }">
          <Icon name="plus" class="mr-1" />
          {{ t('admin.personalMenu.create') }}
        </button>
      </div>
    </div>

    <div class="card">
      <div v-if="loadFailed" class="p-6 text-center text-sm text-red-600 dark:text-red-400" role="alert">
        {{ t('admin.personalMenu.loadFailed') }}
      </div>
      <div v-else-if="busy && !items.length" class="p-6 text-center text-sm text-gray-500" role="status">
        {{ t('common.loading') }}
      </div>
      <EmptyState
        v-else-if="!items.length"
        :title="t('admin.personalMenu.empty')"
        :description="t('admin.personalMenu.emptyHint')"
      >
        <template #icon><Icon name="users" size="xl" class="text-primary-500" /></template>
      </EmptyState>
      <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
        <li
          v-for="item in items"
          :key="item.id"
          class="flex flex-col gap-3 px-4 py-4 sm:flex-row sm:items-center sm:justify-between sm:px-5"
        >
          <div class="flex min-w-0 items-center gap-3">
            <span class="shrink-0 rounded-xl bg-primary-50 p-2 text-primary-600 dark:bg-primary-900/20 dark:text-primary-400">
              <Icon :name="item.icon" size="lg" />
            </span>
            <div class="min-w-0">
              <p class="break-words font-medium text-gray-900 dark:text-white">{{ item.title }}</p>
              <div class="mt-1 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-300">
                <span class="badge" :class="item.audience === 'svip' ? 'badge-warning' : 'badge-gray'">
                  {{ t(`admin.announcements.audiences.${item.audience}`) }}
                </span>
                <span>{{ t(`admin.personalMenu.modes.${item.mode}`) }}</span>
                <span class="tabular-nums">{{ t('admin.personalMenu.order') }} {{ item.sort_order }}</span>
              </div>
            </div>
          </div>
          <div class="flex shrink-0 flex-wrap items-center gap-2">
            <Toggle
              :model-value="item.enabled"
              :aria-label="t('admin.personalMenu.toggle', { title: item.title })"
              :disabled="busy"
              @update:model-value="setEnabled(item.id, $event)"
            />
            <span class="mr-auto text-xs text-gray-500 sm:mr-4 dark:text-dark-300">
              {{ t(item.enabled ? 'common.enabled' : 'common.disabled') }}
            </span>
            <button class="btn btn-secondary btn-sm" :disabled="busy" @click="edit(item.id)">
              <Icon name="edit" size="sm" class="mr-1" />
              {{ t('common.edit') }}
            </button>
            <button
              class="rounded-lg p-2 text-gray-500 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20 dark:hover:text-red-400"
              :title="t('common.delete')"
              :aria-label="t('common.delete')"
              :disabled="busy"
              @click="pendingDelete = item"
            >
              <Icon name="trash" />
            </button>
          </div>
        </li>
      </ul>
    </div>

    <PersonalMenuEditor
      v-if="editor"
      :item="editor.item"
      @close="editor = null"
      @saved="onSaved"
    />
    <ConfirmDialog
      :show="!!pendingDelete"
      :title="t('admin.personalMenu.delete')"
      :message="t('admin.personalMenu.deleteConfirm', { title: pendingDelete?.title })"
      :confirm-text="t('common.delete')"
      danger
      @confirm="remove"
      @cancel="pendingDelete = null"
    />
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminPersonalMenuAPI, type PersonalMenuSummary, type PersonalMenuItem } from '@/api/personalMenu'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { usePersonalMenuStore } from '@/stores/personalMenu'
import PersonalMenuEditor from './PersonalMenuEditor.vue'

const { t } = useI18n()
const appStore = useAppStore()
const personalMenuStore = usePersonalMenuStore()
const items = ref<PersonalMenuSummary[]>([])
const editor = ref<{ item: PersonalMenuItem | null } | null>(null)
const pendingDelete = ref<PersonalMenuSummary | null>(null)
const busy = ref(false)
const loadFailed = ref(false)

async function load() {
  busy.value = true
  loadFailed.value = false
  try {
    const result = await adminPersonalMenuAPI.list()
    items.value = result.sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
  } catch {
    loadFailed.value = true
  } finally {
    busy.value = false
  }
}

async function edit(id: number) {
  busy.value = true
  try {
    editor.value = { item: await adminPersonalMenuAPI.get(id) }
  } catch {
    appStore.showError(t('admin.personalMenu.loadFailed'))
  } finally {
    busy.value = false
  }
}

function onSaved(message = t('common.saved')) {
  editor.value = null
  appStore.showSuccess(message)
  void personalMenuStore.fetchMenu(true)
  return load()
}

async function setEnabled(id: number, enabled: boolean) {
  if (busy.value) return
  busy.value = true
  try {
    await adminPersonalMenuAPI.setEnabled(id, enabled)
    await onSaved()
  } catch {
    appStore.showError(t('admin.personalMenu.saveFailed'))
  } finally {
    busy.value = false
  }
}

async function remove() {
  if (!pendingDelete.value || busy.value) return
  const { id } = pendingDelete.value
  pendingDelete.value = null
  busy.value = true
  try {
    await adminPersonalMenuAPI.remove(id)
    await onSaved(t('common.deleted'))
  } catch {
    appStore.showError(t('admin.personalMenu.deleteFailed'))
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>
