import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router, { restoreSession } from './router'
import i18n, { initI18n } from './i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { updateFavicon } from '@/utils/branding'
import { isIOSDevice } from '@/utils/device'
import { applyAppearance } from '@/utils/appearance'
import './style.css'

function initIOSViewportZoomFix() {
  // iOS Safari 在输入框字号小于 16px 时聚焦会自动放大页面，且失焦后不会恢复。
  // 限制 maximum-scale 可阻止该行为；iOS 10+ 用户仍可双指手动缩放，不影响可访问性。
  // 仅在 iOS 设备上注入，避免影响 Android Chrome 的手动缩放能力。
  if (!isIOSDevice()) return

  const viewport = document.querySelector('meta[name="viewport"]')
  if (!viewport) return

  const content = viewport.getAttribute('content') || ''
  if (/maximum-scale/i.test(content)) return
  viewport.setAttribute('content', `${content}, maximum-scale=1.0`)
}


function initVitePreloadErrorRecovery() {
  // 热升级/滚动发版后，已打开的旧标签页按需加载已被新版本替换的静态资源时，
  // 后端对缺失的 /assets/* 返回 404 + no-store，此处与 router.onError 共享
  // 10 秒防死循环保护，自动刷新一次拉取最新 index.html。
  window.addEventListener('vite:preloadError', (event) => {
    const reloadKey = 'chunk_reload_attempted'
    const lastReload = sessionStorage.getItem(reloadKey)
    const now = Date.now()
    if (!lastReload || now - parseInt(lastReload, 10) > 10000) {
      event.preventDefault()
      sessionStorage.setItem(reloadKey, now.toString())
      window.location.reload()
    }
  })
}

function bootstrap() {
  // Apply theme class globally before app mount to keep all routes consistent.
  applyAppearance()
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener?.('change', () => applyAppearance())
  initIOSViewportZoomFix()
  initVitePreloadErrorRecovery()

  const app = createApp(App)
  const pinia = createPinia()
  app.use(pinia)

  // Initialize settings from injected config BEFORE mounting (prevents flash)
  // This must happen after pinia is installed but before router and i18n
  const appStore = useAppStore()
  appStore.initFromInjectedConfig()
  // Overlap the largest visible image with route chunks. The URL is hashed
  // by Vite and shared with CharacterStage, including under a custom base.
  const settings = appStore.cachedPublicSettings
  if (/^\/(home\/?)?$/.test(location.pathname) && settings && !settings.home_content?.trim() &&
      !settings.compact_home_enabled && !settings.backend_mode_enabled) {
    const poster = document.createElement('link')
    poster.rel = 'preload'
    poster.as = 'image'
    poster.href = new URL('./assets/characters/deepseek.webp', import.meta.url).href
    document.head.appendChild(poster)
  }

  // Set document title immediately after config is loaded
  if (appStore.siteName && appStore.siteName !== 'Sub2API') {
    document.title = `${appStore.siteName} - AI API Gateway`
  }
  updateFavicon(appStore.siteLogo)

  restoreSession()
  initI18n(router, () => useAuthStore().isAdmin)
  app.use(i18n)
  app.use(router)
  app.mount('#app')
  router.isReady().then(() => document.getElementById('startup')?.remove()).catch(() => {
    document.getElementById('retry-start')?.removeAttribute('hidden')
  })
}

bootstrap()
