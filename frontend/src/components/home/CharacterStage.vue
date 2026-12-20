<template>
  <div ref="stage" class="showcase" :data-character="current.id">
    <div class="scene" aria-live="polite">
      <div class="podium"></div>
      <div class="foot-shadow"></div>
      <button type="button" class="figure" :aria-label="t('home.stage.turn', { name: current.name })"
        :disabled="!ready" @click="player?.turn()" @pointermove="look" @pointerleave="player?.look(0, 0)">
        <Transition name="pose">
          <img v-if="!ready" :key="current.id" :class="current.id" :src="current.poster"
            :alt="current.name" draggable="false" fetchpriority="high" />
        </Transition>
        <canvas ref="canvas" :class="{ ready }" aria-hidden="true"
          @webglcontextlost.prevent="lost" @webglcontextrestored="preference"></canvas>
      </button>
    </div>
    <div class="choices" role="group" :aria-label="t('home.stage.choose')">
      <button v-for="item in cast" :key="item.id" type="button" :aria-pressed="item.id === selected.id"
        @click="select(item)">{{ item.name }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CharacterSurface, playCharacter } from './characterScene'

const { t } = useI18n()
const cast = [
  { id: 'deepseek', name: 'DeepSeek' }, { id: 'gpt', name: 'ChatGPT' },
  { id: 'claude', name: 'Claude' }, { id: 'gemini', name: 'Gemini' }
].map(item => ({
  ...item,
  poster: new URL(`../../assets/characters/${item.id}.webp`, import.meta.url).href,
  model: new URL(`../../assets/characters/${item.id}.glb`, import.meta.url).href
}))
const current = shallowRef(cast[0])
const selected = shallowRef(current.value)
const surface: CharacterSurface = {}
let selection = 0

async function select(item: typeof cast[number]) {
  selected.value = item
  const request = ++selection
  if (current.value === item) return
  // Keep the current frame on screen until its replacement is decoded.
  const image = new Image()
  image.src = item.poster
  try {
    await image.decode()
  } catch {
    if (selection === request) selected.value = current.value
    return
  }
  if (selection === request) current.value = item
}

const canvas = ref<HTMLCanvasElement>()
const stage = ref<HTMLElement>()
const ready = ref(false)
const visible = ref(false)
const allowed = ref(false)
let player: Awaited<ReturnType<typeof playCharacter>>
let observer: IntersectionObserver | undefined
let motion: MediaQueryList | undefined
let inView = false

function look(event: PointerEvent) {
  if (event.pointerType !== 'mouse' || !canvas.value) return
  const rect = canvas.value.getBoundingClientRect()
  player?.look(2 * (event.clientX - rect.left) / rect.width - 1, 2 * (event.clientY - rect.top) / rect.height - 1)
}
function updateVisibility() {
  visible.value = inView && !document.hidden
  player?.setVisible(visible.value)
}
function preference() {
  const connection = (navigator as Navigator & { connection?: {saveData?: boolean; effectiveType?: string} }).connection
  allowed.value = !motion?.matches && !connection?.saveData && !connection?.effectiveType?.includes('2g')
}
function lost() {
  allowed.value = false
  surface.renderer?.dispose()
  surface.renderer = undefined
}

watch([current, allowed], ([item, enabled], _, onCleanup) => {
  ready.value = false
  if (!enabled) return
  const control = new AbortController()
  const stop = watch(visible, (show, _, cancel) => {
    if (!show || player) return
    const timer = window.setTimeout(async () => {
      if (control.signal.aborted || !canvas.value || !visible.value || player) return
      stop()
      try {
        const { playCharacter } = await import('./characterScene')
        if (control.signal.aborted || !canvas.value) return
        const next = await playCharacter(canvas.value, item.model, control.signal, surface)
        if (control.signal.aborted || !next) return
        player = next
        next.setVisible(visible.value)
        ready.value = true
      } catch { /* An unavailable GPU or network leaves the selected poster visible. */ }
    }, 380)
    cancel(() => window.clearTimeout(timer))
  }, { immediate: true })
  onCleanup(() => {
    stop()
    control.abort()
    player = undefined
  })
})
onMounted(() => {
  if (!stage.value || !window.IntersectionObserver || !window.ResizeObserver || !window.WebGL2RenderingContext) return
  motion = window.matchMedia('(prefers-reduced-motion: reduce)')
  motion.addEventListener('change', preference)
  preference()
  observer = new IntersectionObserver(([entry]) => {
    inView = entry.isIntersecting
    updateVisibility()
  })
  observer.observe(stage.value)
  document.addEventListener('visibilitychange', updateVisibility)
})
onUnmounted(() => {
  selection++
  surface.renderer?.dispose()
  observer?.disconnect()
  motion?.removeEventListener('change', preference)
  document.removeEventListener('visibilitychange', updateVisibility)
})
</script>

<style scoped>
.showcase { min-width:0; position:relative; isolation:isolate; --hue:#809cec; }
.showcase[data-character="gpt"] { --hue:#c4a2e5; }
.showcase[data-character="claude"] { --hue:#e29d62; }
.showcase[data-character="gemini"] { --hue:#ad86e8; }
.scene { height:clamp(270px,34vw,430px);position:relative; }
.scene::before { content:"";position:absolute;inset:-20%;background:radial-gradient(ellipse 40% 52%,color-mix(in srgb,var(--hue) 21%,transparent),transparent),radial-gradient(ellipse 48% 48% at 50% 60%,var(--glow),transparent);pointer-events:none; }
.podium { position:absolute;width:66%;height:12%;bottom:4.8%;left:17%;border-radius:50%;background:linear-gradient(90deg,#86c7be,#d4f2e9 20%,#b3e1d8 62%,#91c9c3);box-shadow:0 8px 16px var(--shadow); }
.podium::after { content:"";position:absolute;inset:-14% 0 14%;border-radius:50%;background:radial-gradient(ellipse,#b5d7d5,#e6fff7 55%,white 90%);box-shadow:inset 0 -1px 0 #ffffffcf; }
.dark .podium { background:linear-gradient(90deg,#173536,#315b5a 20%,#224641 62%,#133331); }
.dark .podium::after { background:radial-gradient(ellipse,#234345,#265551 55%,#487970 90%);box-shadow:inset 0 -1px 0 #96f4d2a1; }
.foot-shadow {position:absolute;pointer-events:none;bottom:8%;height:4%;left:31%;width:38%;background:radial-gradient(ellipse,#08252999,transparent 70%);}
.figure,.figure img,.figure canvas {position:absolute;display:block;inset:0;width:100%;height:100%;}
.figure:disabled {cursor:default;}
/* Match the 3D camera's 90% floor line. WebP height includes transparent padding
   on both ends, so scale the visible silhouette and compensate the bottom inset. */
.figure img {width:auto;max-width:none;height:var(--size);top:auto;bottom:calc(10% - var(--size) * var(--pad));left:50%;transform:translateX(-50%);pointer-events:none;}
.figure img.deepseek {--size:83.05%;--pad:.054;}
.figure img.claude {--size:89.32%;--pad:.043;}
.figure img.gemini {--size:90.61%;--pad:.055;}
.figure img.gpt {--size:87.98%;--pad:.034;}
.figure canvas {opacity:0;transition:opacity .26s ease-in-out;}
.figure canvas.ready {opacity:1;}
.pose-enter-active,.pose-leave-active {transition:opacity .26s ease-in-out;}
.pose-enter-from,.pose-leave-to {opacity:0;}
.foot-shadow {border-radius:50%;filter:blur(1px);}
@media(prefers-reduced-motion:reduce){.figure canvas,.pose-enter-active,.pose-leave-active {transition:none;}}
.choices {position:relative;display:grid;grid-template-columns:1.12fr 1.1fr 1fr 1fr;max-width:400px;margin:10px auto 0;}
.choices button {min-height:44px;position:relative;color:var(--quiet);font:500 clamp(11px,1.25vw,14px)/1.3 system-ui,sans-serif;}
.choices button:hover,.choices button[aria-pressed=true] {color:var(--accent);font-weight:650;}
.choices button[aria-pressed=true]::after {content:"";position:absolute;bottom:1px;left:50%;width:21px;height:3px;transform:translateX(-50%);border-radius:4px;background:var(--accent);}
@media(max-width:700px){.scene{height:clamp(215px,60vw,290px)}.showcase{width:min(100%,420px);margin:auto}.choices{margin-top:4px}}
</style>
