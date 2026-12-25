<template>
  <div class="markdown-body" v-html="html"></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import '@/styles/announcement-markdown.css'

const props = defineProps<{ content: string }>()
const html = computed(() => DOMPurify.sanitize(
  marked.parse(props.content || '', { async: false, breaks: true, gfm: true })
))
</script>
