<template>
  <div
    ref="frame"
    class="w-full overflow-hidden bg-gray-100 dark:bg-dark-900"
    :class="fillContainer ? 'absolute inset-0' : 'relative max-h-[min(75vh,48rem)] motion-safe:transition-[aspect-ratio] motion-safe:duration-200'"
    :style="frameStyle"
    :aria-busy="loading || pending !== null"
    data-testid="pelican-animation-preview"
  >
    <iframe
      v-for="preview in previews"
      :key="preview.id"
      class="absolute left-1/2 top-1/2 max-w-none border-0"
      :class="{ 'bg-gray-100 dark:bg-dark-900': fillContainer }"
      :style="viewportStyle(preview)"
      :data-preview-state="preview.id === active?.id ? 'active' : 'pending'"
      :data-preview-id="preview.id"
      :aria-hidden="preview.id !== active?.id"
      :tabindex="preview.id === active?.id ? undefined : -1"
      sandbox=""
      referrerpolicy="no-referrer"
      loading="eager"
      :title="title"
      :srcdoc="preview.html"
      @load="prepareFrame(preview.id, $event)"
    />
    <div
      v-if="showLoading || loadTimedOut"
      class="absolute bottom-2 left-2 flex items-center gap-2 rounded bg-white/90 px-2 py-1 text-xs text-gray-700 shadow-sm dark:bg-dark-800/90 dark:text-gray-200"
      role="status"
      data-testid="pelican-preview-status"
    >
      <span v-if="showLoading" class="h-3 w-3 animate-spin rounded-full border-2 border-gray-300 border-t-primary-600" aria-hidden="true"></span>
      <span>{{ t(loadTimedOut ? 'pelicanTest.previewLoadTimeout' : 'pelicanTest.previewLoading') }}</span>
      <button
        v-if="loadTimedOut"
        type="button"
        class="font-medium text-primary-700 underline dark:text-primary-300"
        data-testid="pelican-preview-retry"
        @click="queuePreview(html)"
      >{{ t('pelicanTest.previewRetry') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { pelicanPreviewBackground, pelicanPreviewViewport } from '@/utils/pelicanPreview'

interface PreviewFrame {
  id: number
  html: string
  viewport: { width: number; height: number }
  background: string | undefined
}

const props = defineProps<{ html: string; title: string; fillContainer?: boolean; loading?: boolean }>()
const { t } = useI18n()
const frame = ref<HTMLElement>()
const size = ref({ width: 0, height: 0 })
const active = shallowRef<PreviewFrame | null>(null)
const pending = shallowRef<PreviewFrame | null>(null)
const showLoading = ref(false)
const loadTimedOut = ref(false)
const previews = computed(() => [active.value, pending.value].filter((preview): preview is PreviewFrame => preview !== null))
// Keep the visible artwork's bounds until the replacement is ready to paint.
const frameStyle = computed(() => {
  const preview = active.value ?? pending.value
  const viewport = preview?.viewport
  return {
    aspectRatio: props.fillContainer ? undefined : viewport ? `${viewport.width} / ${viewport.height}` : '3 / 2',
    backgroundColor: preview?.background,
  }
})
let nextId = 0
let paintFrame: number | undefined
const fade = shallowRef<Animation | null>(null)
let loadTimer: ReturnType<typeof setTimeout> | undefined

// One hint covers both the detail request and document load. A fast switch
// never paints a spinner. Observe after queuePreview has replaced the
// request with a pending iframe so that handoff doesn't restart the timer.
watch(() => props.loading || (!!pending.value && !fade.value), (waiting, _, onCleanup) => {
  showLoading.value = false
  if (!waiting) return
  const timer = setTimeout(() => { showLoading.value = true }, props.fillContainer ? 300 : 250)
  onCleanup(() => clearTimeout(timer))
}, { immediate: true, flush: 'post' })

function clearLoadTimer() {
  if (loadTimer !== undefined) clearTimeout(loadTimer)
  loadTimer = undefined
}

function cancelPendingPaint() {
  if (paintFrame !== undefined) cancelAnimationFrame(paintFrame)
  paintFrame = undefined
}

function queuePreview(html: string) {
  // Don't tear down a partially visible layer. At the end of the fade we
  // read the latest selection, without mounting a third animation.
  if (fade.value) return
  cancelPendingPaint()
  clearLoadTimer()
  loadTimedOut.value = false
  // An empty source during a detail request cancels an obsolete pending
  // document without interrupting the animation already on screen.
  if (!html || active.value?.html === html) {
    pending.value = null
    return
  }
  const candidate: PreviewFrame = {
    id: ++nextId,
    html,
    viewport: pelicanPreviewViewport(html),
    background: pelicanPreviewBackground(html),
  }
  pending.value = candidate
  loadTimer = setTimeout(() => {
    if (pending.value !== candidate) return
    cancelPendingPaint()
    clearLoadTimer()
    pending.value = null
    loadTimedOut.value = true
  }, 10_000)
}

const requestedHTML = computed(() => props.loading ? '' : props.html)
watch(requestedHTML, queuePreview, { immediate: true })

function revealFrame(candidate: PreviewFrame, element: HTMLIFrameElement) {
  clearLoadTimer()
  function complete() {
    if (pending.value !== candidate) return
    fade.value = null
    active.value = candidate
    pending.value = null
    if (requestedHTML.value !== candidate.html) queuePreview(requestedHTML.value)
  }
  if (!props.fillContainer || !active.value || !element.animate ||
      window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
    complete()
    return
  }
  // Fade only the incoming, opaque-backed layer. Fading both would expose
  // the stage background midway, especially on transparent SVGs.
  const animation = element.animate({ opacity: [0, 1] }, {
    duration: 180, easing: 'ease-out', fill: 'forwards',
  })
  fade.value = animation
  animation.onfinish = () => {
    complete()
    animation.cancel()
  }
  animation.oncancel = complete
}

function prepareFrame(id: number, event: Event) {
  const candidate = pending.value
  const element = event.currentTarget as HTMLIFrameElement | null
  if (fade.value || !candidate || candidate.id !== id || element?.dataset.previewId !== String(id)) return
  cancelPendingPaint()
  // Give the loaded document a paint opportunity while the old frame remains
  // visible. Each callback belongs to this immutable frame, never a newer click.
  paintFrame = requestAnimationFrame(() => {
    if (pending.value !== candidate) return
    paintFrame = requestAnimationFrame(() => {
      if (pending.value !== candidate || element.dataset.previewId !== String(id)) return
      paintFrame = undefined
      revealFrame(candidate, element)
    })
  })
}

useResizeObserver(frame, entries => {
  const bounds = entries[0]?.contentRect
  if (bounds) size.value = { width: bounds.width, height: bounds.height }
})

function viewportStyle(preview: PreviewFrame) {
  const { width, height } = preview.viewport
  // object-fit does not apply to iframes. Cover the fixed user stage but
  // keep the full native artwork in the administrator's adaptive preview.
  const fit = props.fillContainer ? Math.max : Math.min
  const scale = fit(size.value.width / width, size.value.height / height)
  const visible = preview.id === active.value?.id
  return {
    width: `${width}px`, height: `${height}px`,
    transform: `translate(-50%, -50%) scale(${scale})`,
    backgroundColor: props.fillContainer ? preview.background : 'transparent',
    opacity: visible ? 1 : 0,
    pointerEvents: visible ? 'auto' as const : 'none' as const,
  }
}

onBeforeUnmount(() => {
  cancelPendingPaint()
  clearLoadTimer()
  pending.value = null
  fade.value?.cancel()
  fade.value = null
})
</script>
