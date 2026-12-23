<template>
  <AppLayout>
    <section class="card p-5 sm:p-7">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('nav.announcements') }}</h2>
        <button type="button" class="text-sm text-primary-700 disabled:opacity-50 dark:text-primary-300"
          :disabled="!store.unreadCount || store.loading" @click="markAll">
          {{ t('announcements.markAllRead') }}
        </button>
      </div>
      <p v-if="store.loadFailed" role="alert" class="mt-5 text-sm text-red-600 dark:text-red-300">
        {{ t('consoleRecords.error') }}
        <button type="button" class="underline" @click="store.fetchAnnouncements(true)">{{ t('common.refresh') }}</button>
      </p>
      <p v-else-if="!store.announcements.length" class="py-10 text-center text-sm text-gray-500 dark:text-dark-300">
        {{ store.loading ? t('common.loading') : t('announcements.empty') }}
      </p>
      <details v-for="item in store.announcements" :key="item.id"
        class="mt-5 border-t border-gray-200 pt-4 dark:border-dark-700" @toggle="onToggle($event, item)">
        <summary class="cursor-pointer break-words font-medium text-gray-900 dark:text-white">
          {{ item.title }}
          <span v-if="!item.read_at" class="ml-1 rounded-md bg-primary-100 px-2 py-0.5 text-xs text-primary-800">{{ t('announcements.unread') }}</span>
          <time class="mt-1 block text-xs text-gray-500 dark:text-dark-300">{{ formatDateTime(item.created_at) }}</time>
        </summary>
        <div class="markdown-body mt-4 overflow-x-auto break-words" v-html="renderMarkdown(item.content)" />
      </details>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useAppStore } from '@/stores/app'
import { useAnnouncementStore } from '@/stores/announcements'
import type { UserAnnouncement } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import { formatDateTime } from '@/utils/format'
import '@/styles/announcement-markdown.css'

const { t } = useI18n()
const store = useAnnouncementStore()
const app = useAppStore()
const renderMarkdown = (content: string) => DOMPurify.sanitize(marked.parse(content || '', { async: false, breaks: true, gfm: true }))
onMounted(() => { void store.fetchAnnouncements() })

async function onToggle(event: Event, item: UserAnnouncement) {
  if (!(event.target as HTMLDetailsElement).open || item.read_at) return
  if (!await store.markAsRead(item.id)) app.showError(t('common.unknownError'))
}
async function markAll() {
  try {
    await store.markAllAsRead()
    app.showSuccess(t('announcements.allMarkedAsRead'))
  } catch {
    app.showError(t('common.unknownError'))
  }
}
</script>
