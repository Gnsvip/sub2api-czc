<template>
  <div ref="stage" class="showcase" :data-character="current.id" @keydown.left.prevent="step(-1)" @keydown.right.prevent="step(1)">
    <div class="scene">
      <div class="podium" aria-hidden="true">
        <svg class="rim" viewBox="0 0 100 100" preserveAspectRatio="none">
          <circle ref="dial" cx="50" cy="50" r="47" pathLength="100" stroke-dasharray="3 22" stroke-dashoffset="1.5" />
        </svg>
      </div>
      <button type="button" class="figure" :class="{ holding }" :aria-label="t('home.stage.turn', { name: current.name })"
        :aria-description="t('home.stage.gestures')" :aria-busy="!!arriving" @click="keyboardTap"
        @pointerdown="press" @pointerup="release" @pointermove="move" @pointerleave="player?.look(0, 0)"
        @pointercancel="cancelPress" @lostpointercapture="cancelPress" @contextmenu.prevent>
        <span ref="actor" class="actor">
          <span class="foot-shadow"></span>
          <Transition name="pose">
            <img v-if="!ready" :class="current.id" :src="current.poster"
              :alt="current.name" draggable="false" fetchpriority="high" />
          </Transition>
          <canvas ref="canvas" :class="{ ready }" aria-hidden="true"
            @webglcontextlost.prevent="lost" @webglcontextrestored="preference"></canvas>
        </span>
      </button>
      <div v-if="arriving" ref="incoming" class="actor incoming" aria-hidden="true">
        <div class="foot-shadow"></div>
        <img :class="arriving.id" :src="arriving.poster" alt="" draggable="false" />
      </div>
      <div class="speech" role="status" aria-live="polite" aria-atomic="true">
        <span v-if="line" :key="replyId">{{ locale === 'en' ? line[1] : line[0] }}</span>
      </div>
      <div v-if="hits" :key="hits" class="love" :class="{ big: hits >= 10, gold: hits >= 50 }" aria-hidden="true">
        <span>♥</span><span v-if="hits >= 20" class="extra">♥</span>+{{ hits }}
        <i v-for="index in sparks" :key="index" :style="{ '--angle': (index * 360 / sparks) + 'deg' }">✦</i>
      </div>
      <button v-for="dir in [-1, 1]" :key="dir" type="button" class="arrow" :class="dir < 0 ? 'prev' : 'next'"
        :aria-label="t(dir < 0 ? 'home.stage.previous' : 'home.stage.next')" @click="step(dir)">
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m9 5 7 7-7 7" /></svg>
      </button>
    </div>
    <div class="choices" role="group" :aria-label="t('home.stage.choose')">
      <button v-for="item in cast" :key="item.id" type="button" :aria-pressed="item.id === selected.id"
        @click="select(item)">{{ item.name }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CharacterSurface, playCharacter } from './characterScene'
import { dialogue, scripts, type Line } from './characterLines'
import { CharacterCombo, CharacterMotion, comboWindow, fullTurn } from './characterMotion'

const { t, locale } = useI18n()
const cast = ([
  { id: 'deepseek', name: 'DeepSeek' }, { id: 'gpt', name: 'ChatGPT' },
  { id: 'claude', name: 'Claude' }, { id: 'gemini', name: 'Gemini' }
] as const).map(item => ({
  ...item,
  lines: dialogue(scripts[item.id]),
  poster: new URL(`../../assets/characters/${item.id}.webp`, import.meta.url).href,
  model: new URL(`../../assets/characters/${item.id}.glb`, import.meta.url).href
}))
const current = shallowRef(cast[0])
const selected = shallowRef(current.value)
const surface: CharacterSurface = {}
const actor = ref<HTMLElement>()
const incoming = ref<HTMLElement>()
const dial = ref<SVGCircleElement>()
const arriving = shallowRef<typeof cast[number]>()
const spin = new CharacterMotion()
const combo = new CharacterCombo()
const line = shallowRef<Line>()
const replyId = ref(0)
const holding = ref(false)
const hits = ref(0)
const sparks = computed(() => hits.value === 100 ? 12 : hits.value >= 50 ? 6 : hits.value >= 10 ? 3 : 0)
let lineTimer = 0
let heartTimer = 0
let holdTimer = 0
let pointer: { id: number; x: number; y: number; lastX: number; moved: boolean } | undefined
let switching = false
let destroyed = false
let transitions: Animation[] = []

const canvas = ref<HTMLCanvasElement>()
const stage = ref<HTMLElement>()
const ready = ref(false)
const visible = ref(false)
const allowed = ref(false)
const activated = ref(false)
let player: Awaited<ReturnType<typeof playCharacter>>
let observer: IntersectionObserver | undefined
let motion: MediaQueryList | undefined
let inView = false

function say(message?: Line) {
  window.clearTimeout(lineTimer)
  replyId.value++
  line.value = message
  if (message) lineTimer = window.setTimeout(() => { line.value = undefined }, 3100)
}

function resetCombo() {
  combo.reset()
  hits.value = 0
  window.clearTimeout(heartTimer)
  say()
}

function greet() {
  if (switching) return
  if (allowed.value) activated.value = true
  const hit = combo.tap(performance.now())
  hits.value = hit.count
  window.clearTimeout(heartTimer)
  heartTimer = window.setTimeout(() => { hits.value = 0 }, comboWindow)
  if (hit.fast && allowed.value) spin.boost()
  if (!hit.speak) return
  const { id, lines } = current.value
  const script = scripts[id]
  if (hit.count === 100) say(script.hundred)
  else if (hit.count === 20) say(script.twenty)
  else if (hit.dizzy && ready.value) say(script.dizzy)
  else say(hit.triple ? lines.triple() : lines.tap())
  player?.react()
}

function keyboardTap(event: MouseEvent) {
  // Physical taps are handled on pointerup, including touch and stylus.
  if (event.detail === 0 && !pointer) greet()
}

function press(event: PointerEvent) {
  if (switching || pointer || !event.isPrimary || event.button !== 0) return
  const el = event.currentTarget as HTMLElement
  el.setPointerCapture(event.pointerId)
  pointer = { id: event.pointerId, x: event.clientX, y: event.clientY, lastX: event.clientX, moved: false }
  holdTimer = window.setTimeout(() => {
    if (!pointer || pointer.moved) return
    resetCombo()
    holding.value = true
    if (allowed.value) activated.value = true
    if (allowed.value) spin.hold(performance.now())
  }, 400)
}

function move(event: PointerEvent) {
  if (!pointer) { look(event); return }
  if (event.pointerId !== pointer.id) return
  const dx = event.clientX - pointer.x
  if (holding.value) {
    if (Math.abs(dx) < 4 && spin.mode !== 'drag') return
    const width = Math.max(150, (event.currentTarget as HTMLElement).clientWidth * 0.68)
    if (allowed.value) spin.drag((event.clientX - pointer.lastX) * fullTurn / width, performance.now())
    pointer.lastX = event.clientX
  } else if (Math.abs(dx) > 9 || Math.abs(event.clientY - pointer.y) > 9) {
    pointer.moved = true
    window.clearTimeout(holdTimer)
  }
}

function cancelPress(event?: PointerEvent) {
  if (event && event.pointerId !== pointer?.id) return
  window.clearTimeout(holdTimer)
  if (holding.value) spin.release(performance.now())
  holding.value = false
  pointer = undefined
}

function release(event: PointerEvent) {
  if (!pointer || pointer.id !== event.pointerId) return
  const dx = event.clientX - pointer.x
  const dy = event.clientY - pointer.y
  const held = holding.value
  const moved = pointer.moved
  cancelPress()
  if (held) return
  if (Math.abs(dx) > 38 && Math.abs(dx) > Math.abs(dy) * 1.3) step(dx < 0 ? 1 : -1)
  else if (!moved && Math.hypot(dx, dy) <= 12) greet()
}

function step(direction: number) {
  const index = cast.indexOf(selected.value)
  void select(cast[(index + direction + cast.length) % cast.length])
}

// Keep the outgoing WebGL scene alive while the next lightweight poster
// follows the opposite arc. Both shadows stay attached to the floor.
async function rotate(item: typeof cast[number]) {
  if (motion?.matches || !actor.value?.animate || !visible.value) return
  arriving.value = item
  await nextTick()
  if (!actor.value || !incoming.value || !dial.value || destroyed) return
  const delta = cast.indexOf(item) - cast.indexOf(current.value)
  const direction = Math.abs(delta) === 3 ? -Math.sign(delta) : Math.sign(delta)
  const arc = (side: number) => Array.from({ length: 13 }, (_, i) => {
    const theta = Math.PI * i / 24
    const z = Math.cos(theta)
    return {
      transform: `translate(${side * 29 * Math.sin(theta)}%, ${-6 * (1 - z)}%) scale(${0.53 + z * 0.47})`,
      opacity: Math.min(1, 1.22 * z)
    }
  })
  const options = { duration: 680, easing: 'cubic-bezier(.4,0,.2,1)', fill: 'both' } as const
  transitions = [
    actor.value.animate(arc(-direction), options),
    incoming.value.animate(arc(direction).reverse(), options),
    dial.value.animate([{ transform: 'rotate(0deg)' }, { transform: `rotate(${90 * direction}deg)` }], options)
  ]
  await Promise.allSettled(transitions.map(animation => animation.finished))
}

async function select(item: typeof cast[number]) {
  selected.value = item
  if (switching || current.value === item) return
  switching = true
  cancelPress()
  resetCombo()
  try {
    // Coalesce a burst of selections. An outdated decode never wins.
    while (!destroyed && current.value !== selected.value) {
      const next = selected.value
      const image = new Image()
      image.src = next.poster
      try { await image.decode() } catch {
        if (next === selected.value) selected.value = current.value
        continue
      }
      if (destroyed || next !== selected.value) continue
      await rotate(next)
      if (destroyed) return
      spin.reset()
      current.value = next
      arriving.value = undefined
      await nextTick()
      transitions.forEach(animation => animation.cancel())
      transitions = []
    }
    if (!destroyed && visible.value) say(scripts[current.value.id].hello)
  } finally {
    switching = false
  }
}

function look(event: PointerEvent) {
  if (event.pointerType !== 'mouse' || !canvas.value) return
  const rect = canvas.value.getBoundingClientRect()
  player?.look(2 * (event.clientX - rect.left) / rect.width - 1, 2 * (event.clientY - rect.top) / rect.height - 1)
}
function updateVisibility() {
  visible.value = inView && !document.hidden
  if (!visible.value) {
    cancelPress()
    resetCombo()
    spin.reset()
    transitions.forEach(animation => animation.cancel())
  }
  player?.setVisible(visible.value)
}
function preference() {
  const connection = (navigator as Navigator & { connection?: {saveData?: boolean; effectiveType?: string} }).connection
  allowed.value = !!window.WebGL2RenderingContext && !!window.ResizeObserver && !motion?.matches &&
    !connection?.saveData && !connection?.effectiveType?.includes('2g')
  if (!allowed.value) {
    cancelPress()
    spin.reset()
    transitions.forEach(animation => animation.cancel())
  }
}
function lost() {
  allowed.value = false
  cancelPress()
  spin.reset()
  surface.renderer?.dispose()
  surface.renderer = undefined
}

watch([current, allowed, activated], ([item, enabled, interactive], _, onCleanup) => {
  ready.value = false
  if (!enabled || !interactive) return
  const control = new AbortController()
  const stop = watch(visible, (show, _, cancel) => {
    if (!show || player) return
    const timer = window.setTimeout(async () => {
      if (control.signal.aborted || !canvas.value || !visible.value || player) return
      stop()
      try {
        const { playCharacter } = await import('./characterScene')
        if (control.signal.aborted || !canvas.value) return
        const next = await playCharacter(canvas.value, item.model, control.signal, surface, item.id, spin)
        if (control.signal.aborted || !next) return
        player = next
        next.setVisible(visible.value)
        ready.value = true
      } catch { /* An unavailable GPU or network leaves the selected poster visible. */ }
    }, 0)
    cancel(() => window.clearTimeout(timer))
  }, { immediate: true })
  onCleanup(() => {
    stop()
    control.abort()
    player = undefined
  })
})
onMounted(() => {
  if (!stage.value || !window.IntersectionObserver) return
  motion = window.matchMedia('(prefers-reduced-motion: reduce)')
  motion.addEventListener?.('change', preference)
  preference()
  observer = new IntersectionObserver(([entry]) => {
    inView = entry.isIntersecting
    updateVisibility()
  })
  observer.observe(stage.value)
  document.addEventListener('visibilitychange', updateVisibility)
  window.addEventListener('blur', blur)
})
function blur() { cancelPress() }
onUnmounted(() => {
  destroyed = true
  cancelPress()
  resetCombo()
  transitions.forEach(animation => animation.cancel())
  surface.renderer?.dispose()
  observer?.disconnect()
  motion?.removeEventListener?.('change', preference)
  document.removeEventListener('visibilitychange', updateVisibility)
  window.removeEventListener('blur', blur)
})
</script>

<style scoped>
.showcase { min-width:0; position:relative; isolation:isolate; --hue:#809cec; }
.showcase[data-character="gpt"] { --hue:#c4a2e5; }
.showcase[data-character="claude"] { --hue:#e29d62; }
.showcase[data-character="gemini"] { --hue:#ad86e8; }
.scene { height:clamp(270px,34vw,430px);position:relative;margin-top:28px; }
.scene::before { content:"";position:absolute;inset:-20%;background:radial-gradient(ellipse 40% 52%,color-mix(in srgb,var(--hue) 21%,transparent),transparent),radial-gradient(ellipse 48% 48% at 50% 60%,var(--glow),transparent);pointer-events:none; }
.podium { position:absolute;width:79%;height:15%;bottom:3.8%;left:10.5%;border-radius:50%;background:linear-gradient(90deg,#86c7be,#d4f2e9 20%,#b3e1d8 62%,#91c9c3);box-shadow:0 8px 16px var(--shadow); }
.podium::after { content:"";position:absolute;inset:-14% 0 14%;border-radius:50%;background:radial-gradient(ellipse,#b5d7d5,#e6fff7 55%,white 90%);box-shadow:inset 0 -1px 0 #ffffffcf; }
.dark .podium { background:linear-gradient(90deg,#173536,#315b5a 20%,#224641 62%,#133331); }
.dark .podium::after { background:radial-gradient(ellipse,#234345,#265551 55%,#487970 90%);box-shadow:inset 0 -1px 0 #96f4d2a1; }
.foot-shadow {position:absolute;pointer-events:none;bottom:8%;height:4%;left:31%;width:38%;background:radial-gradient(ellipse,#08252999,transparent 70%);}
.rim {position:absolute;top:-7%;left:3%;width:94%;height:87%;border-radius:50%;border:1px solid color-mix(in srgb,var(--accent) 20%,transparent);z-index:1;}
.rim circle {transform-origin:50px 50px;fill:none;stroke:var(--accent);stroke-width:3;opacity:.62;}
.figure,.actor,.actor img,.figure canvas {position:absolute;display:block;inset:0;width:100%;height:100%;}
.figure {z-index:2;touch-action:pan-y pinch-zoom;user-select:none;-webkit-touch-callout:none;-webkit-tap-highlight-color:transparent;border-radius:15%;}
.figure.holding {cursor:grabbing;}
.actor {transform-origin:50% 90%;pointer-events:none;}
.incoming {z-index:3;opacity:0;}
/* Match the 3D camera's 90% floor line. WebP height includes transparent padding
   on both ends, so scale the visible silhouette and compensate the bottom inset. */
.actor img {width:auto;max-width:none;height:var(--size);top:auto;bottom:calc(10% - var(--size) * var(--pad));left:50%;transform:translateX(-50%);pointer-events:none;}
.actor img.deepseek {--size:83.05%;--pad:.054;}
.actor img.claude {--size:89.32%;--pad:.043;}
.actor img.gemini {--size:90.61%;--pad:.055;}
.actor img.gpt {--size:87.98%;--pad:.034;}
.figure canvas {opacity:0;}
.figure canvas.ready {opacity:1;transition:opacity .26s ease-in-out;}
.pose-enter-active,.pose-leave-active {transition:opacity .26s ease-in-out;}
.pose-leave-to {opacity:0;}
.foot-shadow {border-radius:50%;filter:blur(1px);}
.arrow {position:absolute;top:46%;z-index:4;display:grid;place-items:center;width:44px;height:44px;border-radius:50%;color:var(--accent);touch-action:manipulation;}
.arrow svg {background:var(--paper);box-shadow:0 3px 13px var(--shadow);padding:8px;width:35px;height:35px;border-radius:50%;}
.prev {left:1%;}
.prev svg {transform:rotate(180deg);}
.next {right:1%;}
.speech,.love {position:absolute;pointer-events:none;z-index:5;}
.speech {bottom:96%;left:0;right:0;text-align:center;display:flex;justify-content:center;}
.speech span {position:relative;max-width:98%;border-radius:16px;background:var(--paper);box-shadow:0 5px 18px var(--shadow);padding:9px 15px;font-size:clamp(12px,1.14vw,15px);line-height:1.45;font-weight:550;text-wrap:balance;}
.speech span::after {content:'';position:absolute;left:calc(50% - 6px);bottom:-5px;width:12px;height:12px;border-radius:2px;transform:rotate(45deg);background:inherit;}
.love {top:39%;right:14%;color:#e24770;font:bold 19px/1 system-ui,sans-serif;display:flex;align-items:center;gap:3px;font-variant-numeric:tabular-nums;text-shadow:0 1px 5px var(--paper);}
.love span {font-size:1.35em;}
.love .extra {position:absolute;left:-7px;top:-9px;font-size:0.85em;transform:rotate(-18deg);}
.love.big {font-size:22px;}
.love.gold {color:#ca7a06;}
.dark .love {color:#ff94b9;}
.dark .love.gold {color:#ffd462;}
.love i {position:absolute;left:40%;top:30%;font-size:12px;font-style:normal;transform:rotate(var(--angle)) translateY(-26px);}
@media(prefers-reduced-motion:no-preference){
  .love {animation:float-heart 1.3s ease-out both;}
  .love i {animation:spark .85s ease-out both;}
  .speech span {animation:reply 3.1s ease both;}
  .arrow:hover svg {scale:1.08;}
}
@keyframes float-heart {
  0% {transform:translateY(0) scale(.94);}
  17% {transform:translateY(-8px) scale(1.12);}
  67% {opacity:1;}
  100% {transform:translateY(-52px);opacity:0;}
}
@keyframes spark {
  from {transform:rotate(var(--angle)) translateY(-13px);}
  to {transform:rotate(var(--angle)) translateY(-42px);opacity:0;}
}
@keyframes reply {
  0%,100% {opacity:0;transform:translateY(5px);}
  6%,92% {opacity:1;transform:translateY(0);}
}
@media(prefers-reduced-motion:reduce){.figure canvas.ready,.pose-enter-active,.pose-leave-active {transition:none;}}
.choices {position:relative;display:grid;grid-template-columns:1.12fr 1.1fr 1fr 1fr;max-width:400px;margin:10px auto 0;}
.choices button {min-height:44px;position:relative;color:var(--quiet);font:500 clamp(11px,1.25vw,14px)/1.3 system-ui,sans-serif;}
.choices button:hover,.choices button[aria-pressed=true] {color:var(--accent);font-weight:650;}
.choices button[aria-pressed=true]::after {content:"";position:absolute;bottom:1px;left:50%;width:21px;height:3px;transform:translateX(-50%);border-radius:4px;background:var(--accent);}
@media(max-width:700px){.scene{height:clamp(215px,60vw,290px);margin-top:48px}.showcase{width:min(100%,420px);margin:auto}.choices{margin-top:4px}.love{right:12%}.speech span{padding:7px 12px}}
</style>
