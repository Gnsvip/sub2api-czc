<template>
  <!-- Custom Home Content: Full Page Mode -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <!-- iframe mode -->
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <!-- HTML mode - SECURITY: homeContent is admin-only setting, XSS risk is acceptable -->
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Compact Home Page -->
  <div
    v-else-if="compactHomeEnabled"
    data-testid="compact-home"
    class="flex min-h-screen flex-col bg-gray-50 text-gray-900 dark:bg-dark-950 dark:text-white"
  >
    <header class="border-b border-gray-200 px-4 py-4 sm:px-6 dark:border-dark-800">
      <nav class="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 items-center gap-3">
          <img
            :src="siteLogo || '/logo.svg'"
            alt="Logo"
            class="h-9 w-9 shrink-0 rounded-lg object-contain"
          />
          <span class="min-w-0 truncate text-base font-semibold">{{ siteName }}</span>
        </div>
        <div class="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2">
          <LocaleSwitcher />
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800"
            :title="t('home.tutorial')"
            :aria-label="t('home.tutorial')"
          >
            <Icon name="book" size="md" />
          </a>
          <button
            v-if="contactInfo"
            type="button"
            class="flex h-10 w-10 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800"
            aria-haspopup="dialog"
            :title="t('home.contact')"
            :aria-label="t('home.contact')"
            @click="contactOpen = true"
          >
            <Icon name="chat" size="md" />
          </button>
          <button
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="destination"
            class="inline-flex min-h-10 shrink-0 items-center justify-center rounded-lg bg-gray-900 px-4 py-2 text-sm font-medium text-white hover:bg-gray-800 dark:bg-white dark:text-gray-900 dark:hover:bg-gray-200"
          >
            {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <main class="flex min-w-0 flex-1 items-center justify-center px-4 py-16 sm:px-6">
      <div class="min-w-0 max-w-2xl text-center">
        <img
          :src="siteLogo || '/logo.svg'"
          alt="Logo"
          class="mx-auto mb-6 h-20 w-20 rounded-2xl object-contain"
        />
        <h1 class="[overflow-wrap:anywhere] text-3xl font-bold md:text-4xl">{{ siteName }}</h1>
        <p class="mt-4 whitespace-pre-wrap [overflow-wrap:anywhere] text-base text-gray-600 dark:text-dark-300">{{ siteSubtitle }}</p>
        <router-link
          :to="primaryDestination"
          class="mt-8 inline-flex min-h-10 items-center justify-center rounded-lg bg-primary-600 px-5 py-2.5 text-sm font-medium text-white hover:bg-primary-700"
        >
          {{ primaryLabel }}
        </router-link>
      </div>
    </main>

    <footer class="min-w-0 border-t border-gray-200 px-4 py-5 text-center text-sm text-gray-500 [overflow-wrap:anywhere] sm:px-6 dark:border-dark-800 dark:text-dark-400">
      &copy; {{ currentYear }} {{ siteName }}
    </footer>
  </div>

  <div v-else class="landing" id="home-top">
    <div class="intro">
      <header class="wrap">
        <div class="brand"><img :src="siteLogo || '/logo.svg'" alt="" />{{ siteName }}</div>
        <nav>
          <a href="#quick">{{ t('home.docs') }}</a>
          <a :href="docUrl" target="_blank" rel="noopener noreferrer">{{ t('home.tutorial') }}</a>
          <a href="#services">{{ t('home.stage.services') }}</a>
          <a href="#help">{{ t('home.stage.help') }}</a>
          <button v-if="contactInfo" type="button" aria-haspopup="dialog" @click="contactOpen = true">
            {{ t('home.contact') }}
          </button>
        </nav>
        <div class="actions">
          <div class="tools">
            <LocaleSwitcher />
            <button type="button" :aria-label="isDark ? t('home.switchToLight') : t('home.switchToDark')" @click="toggleTheme">
              <Icon :name="isDark ? 'sun' : 'moon'" size="md" />
            </button>
          </div>
          <div class="access">
            <router-link class="login" :class="{ secondary: canRegister }" :to="destination">
              {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
            </router-link>
            <router-link v-if="canRegister" class="register" to="/register">{{ t('auth.signUp') }}</router-link>
          </div>
        </div>
      </header>
      <main class="wrap split">
        <div class="copy">
          <div class="eyebrow">{{ t('home.stage.welcome', { site: siteDomain || siteName }) }}</div>
          <h1>{{ t('home.stage.title') }} <span>{{ t('home.stage.subtitle') }}</span></h1>
          <p>{{ t('home.stage.lead') }}</p>
          <div class="buttons">
            <router-link class="start" :to="primaryDestination">
              {{ primaryLabel }} <Icon name="arrowRight" />
            </router-link>
            <a :href="docUrl" target="_blank" rel="noopener noreferrer"><Icon name="book" />{{ t('home.tutorial') }}</a>
          </div>
          <ul class="benefits">
            <li v-for="key in benefits" :key="key">
              <Icon name="checkCircle" size="sm" />{{ t('home.stage.' + key) }}
            </li>
          </ul>
        </div>
        <CharacterStage />
      </main>
      <ul class="wrap brands">
        <li v-for="[id, name] in brands" :key="id">
          <ProviderIcon :provider="id" :size="22" />{{ name }}
        </li>
      </ul>
    </div>
    <section id="quick">
      <div class="wrap split">
        <div>
          <div class="eyebrow">{{ t('home.docs') }}</div>
          <h2>{{ t('home.stage.tools') }}</h2>
          <p>{{ t('home.stage.setup') }}</p>
          <div class="address"><code>{{ endpoint }}</code>
            <button type="button" :aria-label="t('home.stage.copyAddress')" @click="copy(endpoint)"><Icon name="copy" /></button>
          </div>
        </div>
        <div class="terminal-container">
          <div class="codebar">
            <button v-for="(item,index) in snippets" :key="item.name" type="button"
              :aria-pressed="selected === index" @click="selected = index">{{ item.name }}</button>
            <button class="ml-auto" type="button" :aria-label="t('home.stage.copyCode')" @click="copy(snippets[selected].code)"><Icon name="copy" /></button>
          </div>
          <pre><code>{{ snippets[selected].code }}</code></pre>
        </div>
      </div>
    </section>
    <section id="services">
      <div class="wrap">
        <div class="eyebrow">{{ t('home.stage.services') }}</div>
        <h2>{{ t('home.stage.flow') }}</h2>
        <div class="features">
          <article v-for="item in features" :key="item.key">
            <Icon :name="item.icon" size="lg" />
            <h3>{{ t('home.stage.' + item.key) }}</h3>
            <p>{{ t('home.stage.' + item.key + 'Text') }}</p>
          </article>
        </div>
      </div>
    </section>
    <section id="help">
      <div class="wrap faq">
        <div class="faq-label" aria-hidden="true">FAQ</div>
        <h2>{{ t('home.stage.faqTitle') }}</h2>
        <details v-for="[question, answer] in questions" :key="question">
          <summary>{{ t('home.stage.' + question) }} <Icon name="chevronDown" size="sm" /></summary>
          <p>{{ t('home.stage.' + answer) }}</p>
        </details>
        <a class="guide" :href="docUrl" target="_blank" rel="noopener noreferrer">{{ t('home.stage.guide') }} <Icon name="arrowRight" /></a>
      </div>
    </section>
    <footer class="wrap">
      <span>© {{ currentYear }} {{ siteName }}</span>
      <a href="#home-top">{{ t('home.stage.top') }}</a>
    </footer>
  </div>

  <BaseDialog
    v-if="!hasHomeContent && contactInfo"
    :show="contactOpen"
    :title="t('home.contact')"
    width="narrow"
    close-on-click-outside
    @close="contactOpen = false"
  >
    <div class="flex items-center gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-800">
      <span class="min-w-0 flex-1 select-text whitespace-pre-wrap text-base font-medium text-gray-900 [overflow-wrap:anywhere] dark:text-white">{{ contactInfo }}</span>
      <button type="button" class="btn btn-secondary btn-sm shrink-0 gap-1.5" @click="copy(contactValue)">
        <Icon name="copy" size="sm" />{{ t('common.copy') }}
      </button>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import CharacterStage from '@/components/home/CharacterStage.vue'
import ProviderIcon from '@/components/user/monitor/ProviderIcon.vue'
import { resolveApiEndpointFromSettings } from '@/utils/apiEndpoint'
import { useClipboard } from '@/composables/useClipboard'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { resolveDocumentationUrl } from '@/utils/docUrl'

const { t } = useI18n()

const authStore = useAuthStore()
const appStore = useAppStore()

// Site settings - directly from appStore (already initialized from injected config)
const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteDomain = computed(() => siteName.value.trim().toLowerCase() === 'aifxo' ? 'aifxo.com' : '')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const docUrl = computed(() => resolveDocumentationUrl(appStore.cachedPublicSettings?.doc_url ?? appStore.docUrl))
const contactOpen = ref(false)
const contactInfo = computed(() => (appStore.cachedPublicSettings?.contact_info ?? appStore.contactInfo ?? '').trim())
// For a single labelled contact, copy the identifier ready to paste into the app.
const contactValue = computed(() => contactInfo.value.match(/^(?:QQ|微信|WeChat)\s*[:：]\s*([\w-]+)$/i)?.[1] ?? contactInfo.value)
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
const compactHomeEnabled = computed(() => appStore.cachedPublicSettings?.compact_home_enabled === true)

// Check if homeContent is a URL (for iframe display)
const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

// Theme
const isDark = ref(document.documentElement.classList.contains('dark'))

// Auth state
const isAuthenticated = computed(() => authStore.isAuthenticated)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => isAdmin.value ? '/admin/dashboard' : '/dashboard')
const destination = computed(() => isAuthenticated.value ? dashboardPath.value : '/login')
const canRegister = computed(() =>
  !isAuthenticated.value && appStore.publicSettingsLoaded && !appStore.backendModeEnabled &&
  appStore.cachedPublicSettings?.registration_enabled === true
)
const primaryDestination = computed(() => canRegister.value ? '/register' : destination.value)
const primaryLabel = computed(() => {
  if (isAuthenticated.value) return t('home.goToDashboard')
  return canRegister.value ? t('home.registerNow') : t('home.login')
})
const brands = [['anthropic', 'Claude'], ['openai', 'ChatGPT'], ['gemini', 'Gemini'], ['grok', 'Grok']]
const benefits = ['creditRate', 'payAsYouGo', 'noExpiry', 'failover'] as const
const features = [
  { key: 'connect', icon: 'terminal' }, { key: 'switch', icon: 'sparkles' },
  { key: 'failover', icon: 'refresh' }, { key: 'usage', icon: 'creditCard' }
] as const
const questions = [
  ['pricingQuestion', 'pricingAnswer'],
  ['personalQuestion', 'personalAnswer'],
  ['providerQuestion', 'providerAnswer'],
  ['balanceQuestion', 'balanceAnswer'],
  ['q1', 'a1'], ['q2', 'a2'], ['q3', 'a3']
] as const
const selected = ref(0)
const endpoint = computed(() => resolveApiEndpointFromSettings(appStore.cachedPublicSettings))
const snippets = computed(() => {
  const base = endpoint.value.replace(/\/v1\/?$/i, '')
  const v1 = base + '/v1'
  const quote = (value: string) => "'" + value.replace(/'/g, "'\\''") + "'"
  return [
    { name: 'Claude Code', code: [
      'export ANTHROPIC_BASE_URL=' + quote(base),
      'export ANTHROPIC_AUTH_TOKEN="YOUR_API_KEY"', 'claude'
    ].join('\n') },
    { name: 'OpenAI SDK', code: [
      'from openai import OpenAI', 'client = OpenAI(', '    base_url=' + JSON.stringify(v1) + ',',
      '    api_key="YOUR_API_KEY"', ')'
    ].join('\n') },
    { name: 'cURL', code: 'curl ' + quote(v1 + '/models') + ' \\\n  -H "Authorization: Bearer YOUR_API_KEY"' }
  ]
})
const { copyToClipboard: copy } = useClipboard()

// Current year for footer
const currentYear = computed(() => new Date().getFullYear())

// Toggle theme
function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
}

// Initialize theme
function initTheme() {
  const savedTheme = localStorage.getItem('theme')
  if (
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  ) {
    isDark.value = true
    document.documentElement.classList.add('dark')
  }
}

onMounted(() => {
  initTheme()

  // Check auth state
  authStore.checkAuth()

  // Ensure public settings are loaded (will use cache if already loaded from injected config)
  if (!appStore.publicSettingsLoaded) {
    appStore.fetchPublicSettings()
  }
})
</script>

<style scoped>
.landing {
  --bg:#f5fbf9;--paper:#fff;--ink:#113139;--quiet:#496871;--edge:#d8eae6;--accent:#087f72;
  --on:#fff;--glow:#c9f6e7;--shadow:#0f615529;--haze:#e4faf3;
  background:var(--bg);color:var(--ink);overflow:clip;
  /* A taller translated headline must not scroll the navigation offscreen. */
  overflow-anchor:none;
}
.dark .landing {
  --bg:#0b191d;--paper:#102126;--ink:#eaf8f7;--quiet:#a4bec3;--edge:#263c40;
  --accent:#66e4d0;--on:#092726;--glow:#104441;--shadow:#010c0e70;--haze:#102c2c;
}
.intro {background:radial-gradient(ellipse 65% 80% at 92% 28%,var(--haze),transparent 92%);}
.wrap {width:89%;max-width:1190px;margin:0 auto;}
.landing header,.landing footer,.landing nav,.actions,.brand,.buttons,.codebar,.address,.guide,.landing summary {display:flex;align-items:center;gap:14px;}
.landing header,.landing footer,.address,.landing summary {justify-content:space-between;}
.landing header {position:relative;z-index:3;padding-top:22px;}
.brand {gap:10px;font:700 26px/1.15 Georgia,"Times New Roman",serif;letter-spacing:.055em;color:var(--accent);overflow-wrap:anywhere;}
.brand img {width:38px;height:38px;border-radius:11px;object-fit:contain;box-shadow:0 3px 9px var(--shadow);}
.landing nav {gap:clamp(14px,2vw,30px);color:var(--quiet);font-size:14px;flex-shrink:0;}
.landing nav > * {display:inline-flex;align-items:center;min-height:40px;white-space:nowrap;}
.landing nav > :focus-visible {outline:2px solid var(--accent);outline-offset:2px;border-radius:4px;}
.landing a:hover,.landing button:hover {color:var(--accent);}
.actions {gap:12px;flex-shrink:0;font-size:14px;}
.tools,.access {display:flex;align-items:center;gap:8px;}
.tools > button {display:grid;place-items:center;min-width:36px;min-height:40px;}
.access a {display:inline-flex;align-items:center;justify-content:center;min-height:40px;padding:0 19px;border-radius:10px;font-weight:600;white-space:nowrap;}
.landing .login {background:var(--ink);color:var(--bg);}
.landing .login:hover {background:var(--accent);color:var(--on);}
.landing .login.secondary {padding:0 12px;background:transparent;color:var(--ink);}
.landing .login.secondary:hover {background:var(--haze);color:var(--accent);}
.landing .register,.landing .register:hover {background:var(--accent);color:var(--on);box-shadow:0 3px 10px var(--shadow);}
.landing .register:hover {filter:brightness(1.06);}
.access a:focus-visible,.buttons a:focus-visible {outline:3px solid var(--accent);outline-offset:3px;}
.split {display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.09fr);gap:22px;align-items:center;}
.landing main {padding:clamp(22px,3.5vw,64px) 0;}
.copy,.brands {position:relative;z-index:1;}
.eyebrow {display:flex;align-items:center;gap:10px;color:var(--accent);font:600 12px/1.35 ui-monospace,Consolas,monospace;letter-spacing:1.5px;}
.eyebrow::before {content:"";width:23px;height:2px;background:currentColor;}
.copy .eyebrow {display:inline-flex;max-width:100%;padding:7px 14px;border:1px solid color-mix(in srgb,var(--accent) 23%,var(--edge));border-radius:999px;background:color-mix(in srgb,var(--paper) 66%,transparent);font-family:inherit;font-size:13px;font-weight:500;line-height:1.4;letter-spacing:.015em;overflow-wrap:anywhere;}
.copy .eyebrow::before {width:7px;height:7px;flex:none;border-radius:50%;background:#13bd79;box-shadow:0 0 0 4px #13bd7920;}
@media(prefers-reduced-motion:no-preference) {
  .copy .eyebrow::before {animation:gateway-pulse 1.9s ease-in-out infinite;}
}
@keyframes gateway-pulse {
  0%,100% {opacity:.72;box-shadow:0 0 0 2px #13bd791f;}
  48% {opacity:1;box-shadow:0 0 0 6px #13bd7933,0 0 14px #13bd7959;}
  82% {box-shadow:0 0 0 9px #13bd7900;}
}
.landing h1 {font-size:clamp(35px,5.45vw,70px);font-weight:800;letter-spacing:-.04em;line-height:1.21;margin:18px 0;}
.landing h1 span {color:var(--accent);display:block;}
.landing p {color:var(--quiet);font-size:clamp(14px,1.5vw,17px);line-height:1.85;max-width:26em;text-wrap:pretty;}
.copy p {max-width:32em;font-size:clamp(14px,1.32vw,16px);}
.buttons {margin-top:22px;flex-wrap:wrap;}
.buttons a {display:inline-flex;align-items:center;justify-content:center;gap:8px;min-height:46px;padding:0 clamp(12px,1.9vw,24px);border-radius:11px;border:1px solid var(--edge);background:var(--paper);font-size:14px;font-weight:600;}
.buttons .start,.buttons .start:hover {background:var(--accent);border-color:var(--accent);color:var(--on);box-shadow:0 5px 17px var(--shadow);}
.buttons a:hover {border-color:var(--accent);filter:brightness(1.05);}
.benefits {display:flex;flex-wrap:wrap;gap:9px clamp(10px,1.25vw,20px);margin:20px 0 0;color:var(--quiet);font-size:clamp(12px,1.05vw,13px);}
.benefits li {display:inline-flex;align-items:center;gap:5px;white-space:nowrap;}
.benefits :deep(svg) {color:var(--accent);flex:none;}
.brands {display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:14px;padding:0 0 35px;}
.brands li {display:flex;justify-content:center;align-items:center;gap:8px;font-size:15px;font-weight:550;min-height:52px;border:1px solid var(--edge);border-radius:14px;background:var(--paper);box-shadow:0 2px 4px color-mix(in srgb,var(--shadow) 35%,transparent);}
.brands li:first-child :deep(svg) {color:#dd7854;}
.brands li:nth-child(3) :deep(svg) {color:#558cf0;}
.landing section {padding:clamp(52px,7vw,105px) 0;border-top:1px solid var(--edge);}
#quick,#help {background:var(--paper);}
.landing h2 {font-size:clamp(26px,3.3vw,40px);font-weight:700;line-height:1.25;margin:13px 0 17px;}
.address {max-width:400px;background:var(--bg);font-size:14px;border:1px solid var(--edge);border-radius:12px;margin-top:23px;padding:4px 14px;overflow-wrap:anywhere;}
.address button,.codebar button {min-height:42px;min-width:34px;}
.terminal-container {border-radius:17px;background:#0e2027;color:#b5eddf;box-shadow:0 10px 30px var(--shadow);overflow:hidden;}
.codebar {border-bottom:1px solid #294348;font-size:13px;padding:5px 15px;color:#bfd0d1;}
.codebar button[aria-pressed=true],.codebar button:hover {color:#81ecd6;}
.terminal-container pre {min-height:154px;padding:18px;font-size:14px;line-height:1.75;white-space:pre-wrap;overflow-wrap:anywhere;}
.features {display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:16px;margin-top:30px;}
.features article {background:var(--paper);border-radius:17px;border:1px solid var(--edge);padding:25px;}
.features article :deep(svg),.guide {color:var(--accent);}
.features h3 {font-size:18px;font-weight:600;margin:16px 0 8px;}
.features p,.landing details p,.guide {font-size:14px;}
.faq {max-width:800px;}
.faq-label,.faq h2 {text-align:center;}
.faq-label {color:var(--accent);font-size:12px;letter-spacing:.2em;font-weight:600;}
.faq h2 {margin-bottom:34px;}
.faq .guide {justify-content:center;margin-top:24px;gap:6px;}
.landing details {border:1px solid var(--edge);border-radius:15px;padding:0 20px;background:var(--paper);}
.landing details + details {margin-top:12px;}
.landing summary {font-size:15px;font-weight:550;cursor:pointer;min-height:56px;list-style:none;}
.landing summary :deep(svg) {color:var(--accent);flex:none;}
@media(prefers-reduced-motion:no-preference) {
  .landing summary :deep(svg) {transition:transform .18s ease;}
}
.landing summary::-webkit-details-marker {display:none;}
.landing details[open] :deep(svg) {transform:rotate(180deg);}
.landing details p {max-width:none;padding:0 0 18px;}
.landing footer {flex-wrap:wrap;padding:26px 0;font-size:12px;color:var(--quiet);}
@media(max-width:1320px){
  .benefits:lang(en) {display:grid;grid-template-columns:repeat(2,max-content);font-size:12px;}
}
@media(max-width:1000px){
  .benefits {display:grid;grid-template-columns:repeat(2,max-content);font-size:12px;}
}
@media(max-width:1060px){
  .wrap {width:92%;}
  .landing header {flex-wrap:wrap;}
  .landing nav {order:3;justify-content:center;width:100%;flex-wrap:wrap;font-size:13px;}
  .features {grid-template-columns:repeat(2,minmax(0,1fr));}
  .features article {padding:18px;}
}
@media(max-width:700px){
  .split {grid-template-columns:minmax(0,1fr);}
  .brand {font-size:21px;gap:6px;}
  .brand img {width:32px;height:32px;}
  .landing header {gap:9px;padding-top:14px;}
  .access a {min-height:44px;padding:0 14px;}
  .tools > button {min-width:44px;min-height:44px;}
  .actions {gap:8px;}
  .landing nav {font-size:12px;gap:12px;}
  .landing h1 {font-size:clamp(31px,8.5vw,44px);margin:0 0 12px;}
  .copy {text-align:center;}
  .copy .eyebrow {justify-content:center;font-size:12px;margin-bottom:12px;}
  .copy p {margin:auto;font-size:13px;}
  .buttons {justify-content:center;margin-top:16px;gap:10px;}
  .buttons a {font-size:13px;}
  .landing main {padding:28px 0 15px;gap:14px;}
  .benefits {margin-top:16px;justify-content:center;gap:8px 22px;}
  .brands {padding:12px 0 22px;gap:10px;}
  .brands li {font-size:13px;}
  .features {gap:12px;}
  .codebar {gap:10px;font-size:12px;padding-inline:10px;}
  .terminal-container pre {font-size:12px;padding:14px;}
}
@media(max-width:460px){
  .landing header {row-gap:2px;}
  .brand {min-width:0;font-size:19px;}
  .actions,.access {gap:4px;}
  .landing nav {justify-content:space-between;gap:0 8px;}
  .tools {gap:0;}
  .features {grid-template-columns:minmax(0,1fr);}
  .brands {grid-template-columns:repeat(2,minmax(0,1fr));}
  .landing details {padding:0 15px;}
  .landing summary {font-size:14px;}
  .landing .faq h2 {margin-bottom:22px;}
}
@media(max-width:360px){
  .landing header {column-gap:4px;}
  .landing nav {column-gap:6px;}
  .brand {font-size:16px;gap:4px;}
  .brand img {width:27px;height:27px;}
  .tools > button {min-width:36px;}
  .access a {padding-inline:10px;}
  .landing .login.secondary {padding-inline:8px;}
  .benefits {column-gap:12px;}
}
</style>
