<template>
  <div class="min-w-0 space-y-4 [overflow-wrap:anywhere]">
    <div v-if="html" class="markdown-body overflow-x-auto" v-html="html"></div>
    <img
      v-if="image"
      :src="image"
      :alt="t('personalMenu.imageAlt')"
      class="mx-auto max-h-[50vh] max-w-full rounded-xl border border-gray-200 bg-white p-2 dark:border-dark-600"
    />
    <div
      v-if="item.copy_text"
      class="flex items-center gap-3 rounded-xl bg-gray-50 px-4 py-3 dark:bg-dark-700"
    >
      <span class="min-w-0 flex-1 select-text whitespace-pre-wrap font-mono text-sm text-gray-800 dark:text-dark-100">{{ item.copy_text }}</span>
      <button
        type="button"
        class="btn btn-secondary btn-sm shrink-0 gap-1.5"
        @click="copyToClipboard(item.copy_text)"
      >
        <Icon :name="copied ? 'check' : 'copy'" size="sm" />
        {{ t(copied ? 'common.copied' : 'common.copy') }}
      </button>
    </div>
    <div v-if="link" class="flex flex-wrap items-center gap-3">
      <a
        class="btn btn-primary gap-2"
        :href="preview ? undefined : link.href"
        :aria-disabled="preview"
        target="_blank"
        rel="noopener noreferrer"
      >
        {{ t('personalMenu.openLink') }}
        <Icon name="externalLink" size="sm" />
      </a>
      <span class="text-xs text-gray-500 dark:text-dark-300">{{ link.host }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { isPersonalMenuLink, type PersonalMenuDetail } from '@/api/personalMenu'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'
import '@/styles/announcement-markdown.css'

const props = defineProps<{
  item: Pick<PersonalMenuDetail, 'content' | 'url' | 'copy_text' | 'image_data'>
  preview?: boolean
}>()
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()
const link = computed(() => isPersonalMenuLink(props.item.url) ? new URL(props.item.url) : null)
const image = computed(() => /^data:image\/(png|jpeg|webp);base64,[a-zA-Z0-9+/]+=*$/.test(props.item.image_data)
  ? props.item.image_data : '')

// No remote embeds in a private entry. Only the separately authorized image can load.
const html = computed(() => {
  if (!props.item.content) return ''
  const source = marked.parse(props.item.content, { async: false, breaks: true, gfm: true })
  const fragment = DOMPurify.sanitize(source, {
    ALLOWED_TAGS: [
      'a', 'p', 'br', 'hr', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'strong', 'b', 'i', 'em',
      'del', 'ul', 'ol', 'li', 'pre', 'code', 'blockquote', 'table', 'thead', 'tbody', 'th', 'tr', 'td'
    ],
    ALLOWED_ATTR: ['href', 'title'],
    ALLOW_DATA_ATTR: false,
    RETURN_DOM_FRAGMENT: true
  })
  if (!fragment) return ''
  const container = document.createElement('div')
  container.append(fragment)
  for (const anchor of container.querySelectorAll('a')) {
    if (props.preview || !isPersonalMenuLink(anchor.getAttribute('href') || '')) {
      anchor.removeAttribute('href')
      continue
    }
    anchor.target = '_blank'
    anchor.rel = 'noopener noreferrer'
  }
  return container.innerHTML
})
</script>
