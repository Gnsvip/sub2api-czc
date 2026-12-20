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
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="md" />
          </a>
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="flex h-10 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-sm font-medium text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="md" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>
          <button
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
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
          :to="isAuthenticated ? dashboardPath : '/login'"
          class="mt-8 inline-flex min-h-10 items-center justify-center rounded-lg bg-primary-600 px-5 py-2.5 text-sm font-medium text-white hover:bg-primary-700"
        >
          {{ isAuthenticated ? t('home.goToDashboard') : t('home.login') }}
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
          <router-link v-if="showModelPlazaEntry" to="/model-plaza">{{ t('nav.modelPlaza') }}</router-link>
          <a href="#quick">{{ t('home.docs') }}</a>
          <a href="#services">{{ t('home.stage.services') }}</a>
          <a href="#help">{{ t('home.stage.help') }}</a>
        </nav>
        <div class="actions">
          <LocaleSwitcher />
          <button type="button" :aria-label="isDark ? t('home.switchToLight') : t('home.switchToDark')" @click="toggleTheme">
            <Icon :name="isDark ? 'sun' : 'moon'" size="md" />
          </button>
          <router-link class="login" :to="destination">{{ isAuthenticated ? t('home.dashboard') : t('home.login') }}</router-link>
        </div>
      </header>
      <main class="wrap split">
        <div class="copy">
          <div class="eyebrow">AI API GATEWAY</div>
          <h1>{{ t('home.stage.title') }} <span>{{ t('home.stage.subtitle') }}</span></h1>
          <p>{{ t('home.stage.lead') }}</p>
          <div class="buttons">
            <router-link class="start" :to="destination">
              {{ isAuthenticated ? t('home.goToDashboard') : t('home.getStarted') }} <Icon name="arrowRight" />
            </router-link>
            <a :href="docUrl" target="_blank" rel="noopener noreferrer"><Icon name="book" />{{ t('home.docs') }}</a>
          </div>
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
      <div class="wrap split">
        <div><h2>{{ t('home.stage.help') }}</h2>
          <a class="guide" :href="docUrl" target="_blank" rel="noopener noreferrer">{{ t('home.stage.guide') }} <Icon name="arrowRight" /></a>
        </div>
        <div>
          <details v-for="entry in questions" :key="entry.question">
            <summary>{{ entry.question }} <Icon name="chevronDown" /></summary>
            <p>{{ entry.answer }}</p>
          </details>
        </div>
      </div>
    </section>
    <footer class="wrap">
      <span>© {{ currentYear }} {{ siteName }}</span>
      <a href="#home-top">{{ t('home.stage.top') }}</a>
    </footer>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import CharacterStage from '@/components/home/CharacterStage.vue'
import ProviderIcon from '@/components/user/monitor/ProviderIcon.vue'
import { resolveApiEndpointFromSettings } from '@/utils/apiEndpoint'
import { useClipboard } from '@/composables/useClipboard'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { resolveDocumentationUrl } from '@/utils/docUrl'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'

const { t } = useI18n()

const authStore = useAuthStore()
const appStore = useAppStore()

// Site settings - directly from appStore (already initialized from injected config)
const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const docUrl = computed(() => resolveDocumentationUrl(appStore.cachedPublicSettings?.doc_url ?? appStore.docUrl))
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
const compactHomeEnabled = computed(() => appStore.cachedPublicSettings?.compact_home_enabled === true)
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))

// Check if homeContent is a URL (for iframe display)
const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

// Theme
const isDark = ref(document.documentElement.classList.contains('dark'))

// Auth state
const isAuthenticated = computed(() => authStore.isAuthenticated)
const modelPlazaRequiresAuth = computed(
  () => appStore.cachedPublicSettings?.model_plaza_require_auth === true,
)
const showModelPlazaEntry = computed(
  () => modelPlazaEnabled.value && (isAuthenticated.value || !modelPlazaRequiresAuth.value),
)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => isAdmin.value ? '/admin/dashboard' : '/dashboard')
const destination = computed(() => isAuthenticated.value ? dashboardPath.value : '/login')
const brands = [['anthropic', 'Claude'], ['openai', 'ChatGPT'], ['gemini', 'Gemini'], ['grok', 'Grok']]
const features = [
  { key: 'connect', icon: 'terminal' }, { key: 'switch', icon: 'sparkles' }, { key: 'usage', icon: 'creditCard' }
] as const
const questions = computed(() => [
  { question: t('home.stage.q1'), answer: t('home.stage.a1') },
  { question: t('home.stage.q2'), answer: t('home.stage.a2') },
  { question: t('home.stage.q3'), answer: t('home.stage.a3') }
])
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
.landing nav {gap:clamp(14px,2vw,30px);color:var(--quiet);font-size:14px;}
.landing a:hover,.landing button:hover {color:var(--accent);}
.actions {gap:12px;flex-shrink:0;font-size:14px;}
.landing .login {background:var(--ink);color:var(--bg);padding:9px 19px;border-radius:10px;font-weight:600;}
.landing .login:hover {background:var(--accent);color:var(--on);}
.split {display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.09fr);gap:22px;align-items:center;}
.landing main {padding:clamp(22px,3.5vw,64px) 0;}
.copy,.brands {position:relative;z-index:1;}
.eyebrow {display:flex;align-items:center;gap:10px;color:var(--accent);font:600 12px/1.35 ui-monospace,Consolas,monospace;letter-spacing:1.5px;}
.eyebrow::before {content:"";width:23px;height:2px;background:currentColor;}
.landing h1 {font-size:clamp(35px,5.45vw,70px);font-weight:800;letter-spacing:-.04em;line-height:1.21;margin:18px 0;}
.landing h1 span {color:var(--accent);display:block;}
.landing p {color:var(--quiet);font-size:clamp(14px,1.5vw,17px);line-height:1.85;max-width:26em;text-wrap:pretty;}
.buttons {margin-top:27px;flex-wrap:wrap;}
.buttons a {display:inline-flex;align-items:center;justify-content:center;gap:8px;min-height:46px;padding:0 clamp(12px,1.9vw,24px);border-radius:11px;border:1px solid var(--edge);background:var(--paper);font-size:14px;font-weight:600;}
.buttons .start,.buttons .start:hover {background:var(--accent);border-color:var(--accent);color:var(--on);box-shadow:0 5px 17px var(--shadow);}
.buttons a:hover {border-color:var(--accent);filter:brightness(1.05);}
.brands {display:grid;grid-template-columns:repeat(4,minmax(0,1fr));border-top:1px solid var(--edge);padding:29px 0 35px;}
.brands li {display:flex;justify-content:center;align-items:center;gap:8px;font-size:16px;font-weight:550;}
.brands li+li {border-left:1px solid var(--edge);}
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
.features {display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:21px;margin-top:30px;}
.features article {background:var(--paper);border-radius:17px;border:1px solid var(--edge);padding:25px;}
.features article :deep(svg),.guide {color:var(--accent);}
.features h3 {font-size:18px;font-weight:600;margin:16px 0 8px;}
.features p,.landing details p,.guide {font-size:14px;}
.landing details {border-bottom:1px solid var(--edge);}
.landing summary {font-weight:550;cursor:pointer;min-height:57px;list-style:none;}
.landing summary::-webkit-details-marker {display:none;}
.landing details[open] :deep(svg) {transform:rotate(180deg);}
.landing details p {max-width:none;padding-bottom:18px;}
.landing footer {flex-wrap:wrap;padding:26px 0;font-size:12px;color:var(--quiet);}
@media(max-width:950px){
  .wrap {width:92%;}
  .landing header {flex-wrap:wrap;}
  .landing nav {order:3;justify-content:center;width:100%;flex-wrap:wrap;font-size:13px;}
  .features article {padding:18px;}
}
@media(max-width:700px){
  .split,.features {grid-template-columns:minmax(0,1fr);}
  .brand {font-size:21px;gap:6px;}
  .brand img {width:32px;height:32px;}
  .landing header {gap:9px;padding-top:14px;}
  .landing .login {padding:9px 12px;}
  .actions {gap:8px;}
  .landing nav {font-size:12px;gap:12px;}
  .landing h1 {font-size:clamp(31px,8.5vw,44px);margin:0 0 12px;}
  .copy {text-align:center;}
  .copy .eyebrow {display:none;}
  .copy p {margin:auto;font-size:13px;}
  .buttons {justify-content:center;margin-top:16px;gap:10px;}
  .buttons a {font-size:13px;}
  .landing main {padding:28px 0 15px;gap:14px;}
  .brands {padding:19px 0;row-gap:18px;}
  .brands li {font-size:13px;}
  .features {gap:12px;}
  .codebar {gap:10px;font-size:12px;padding-inline:10px;}
  .terminal-container pre {font-size:12px;padding:14px;}
}
@media(max-width:460px){
  .brands {grid-template-columns:repeat(2,minmax(0,1fr));}
  .brands li:nth-child(3) {border:0;}
}
</style>
