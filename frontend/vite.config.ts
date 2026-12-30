import { defineConfig, loadEnv, Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import checker from 'vite-plugin-checker'
import { basename, resolve } from 'path'
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { brotliCompressSync, constants, gzipSync } from 'node:zlib'
import { localePacks } from './localePacks'

// Keep the entire official document behind the same server-side policy, including
// its QR code, screenshots and executable examples. Only the neutral CC Switch
// illustration is also used independently by the keys page and console.
const guideImages = new Set(readdirSync(resolve(__dirname, 'guide-content/images')))
guideImages.delete('cc-enable-codex.webp')

// Vite, Docker and the release workflow all write the same go:embed tree.
// HTML is injected at request time and must never have a static encoded copy.
function compressedAssets(): Plugin {
  return {
    name: 'precompress-hashed-assets',
    apply: 'build',
    writeBundle({ dir }, bundle) {
      if (!dir) return
      for (const name of Object.keys(bundle)) {
        if (!/^assets\/.*\.(js|css|svg|json)$/.test(name)) continue
        const file = resolve(dir, name)
        const raw = readFileSync(file)
        if (raw.length < 512) continue
        const br = brotliCompressSync(raw, { params: { [constants.BROTLI_PARAM_QUALITY]: 9 } })
        const gz = gzipSync(raw, { level: 9 })
        if (br.length < raw.length) writeFileSync(file + '.br', br)
        if (gz.length < raw.length) writeFileSync(file + '.gz', gz)
      }
    }
  }
}

function escapeHtml(value: string): string {
  return value.replace(/[&<>"']/g, (character) => ({
    '&': '&amp;',
    '<': '&lt;',
    '>': '&gt;',
    '"': '&quot;',
    "'": '&#39;',
  })[character] || character)
}

function isSafeImageUrl(value: string): boolean {
  const trimmed = value.trim()
  if ((trimmed.startsWith('/') && !trimmed.startsWith('//')) || /^data:image\//i.test(trimmed)) {
    return true
  }
  try {
    const parsed = new URL(trimmed)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
  } catch {
    return false
  }
}

function injectBranding(html: string, config: { site_name?: string; site_logo?: string }): string {
  let brandedHtml = html
  const siteName = config.site_name?.trim()
  if (siteName) {
    brandedHtml = brandedHtml.replace(
      /<title>[^<]*<\/title>/i,
      `<title>${escapeHtml(siteName)} - AI API Gateway</title>`,
    )
  }

  const siteLogo = config.site_logo?.trim()
  if (siteLogo && isSafeImageUrl(siteLogo)) {
    brandedHtml = brandedHtml.replace(
      /<link\s+rel=["']icon["'][^>]*>/i,
      `<link rel="icon" href="${escapeHtml(siteLogo)}" />`,
    )
  }
  return brandedHtml
}

/**
 * Vite 插件：开发模式下注入公开配置到 index.html
 * 与生产模式的后端注入行为保持一致，消除闪烁
 */
function injectPublicSettings(backendUrl: string): Plugin {
  return {
    name: 'inject-public-settings',
    apply: 'serve',
    transformIndexHtml: {
      order: 'pre',
      async handler(html, context) {
        // Keep the isolated tutorial free of inline app-settings scripts.
        if (context.path.startsWith('/guide-content/')) return html
        try {
          const response = await fetch(`${backendUrl}/api/v1/settings/public`, {
            signal: AbortSignal.timeout(2000)
          })
          if (response.ok) {
            const data = await response.json()
            if (data.code === 0 && data.data) {
              const script = `<script>window.__APP_CONFIG__=${JSON.stringify(data.data)};</script>`
              return injectBranding(html, data.data).replace('</head>', `${script}\n</head>`)
            }
          }
        } catch (e) {
          console.warn('[vite] 无法获取公开配置，将回退到 API 调用:', (e as Error).message)
        }
        return html
      }
    }
  }
}

export default defineConfig(({ mode }) => {
  // 加载环境变量
  const env = loadEnv(mode, process.cwd(), '')
  const backendUrl = env.VITE_DEV_PROXY_TARGET || 'http://localhost:8080'
  const devPort = Number(env.VITE_DEV_PORT || 3000)

  return {
    plugins: [
      vue(),
      localePacks(),
      compressedAssets(),
      checker({
        vueTsc: true
      }),
      injectPublicSettings(backendUrl)
    ],
  resolve: {
    alias: {
      '@': resolve(__dirname, 'src'),
      // 使用 vue-i18n 运行时版本，避免 CSP unsafe-eval 问题；
      // v10 起 JIT 编译恒开启，消息编译为 AST 对象而非 JS 代码，无需 unsafe-eval
      'vue-i18n': 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js'
    }
  },
  build: {
    outDir: '../backend/internal/web/dist',
    emptyOutDir: true,
    rollupOptions: {
      input: {
        app: resolve(__dirname, 'index.html'),
        guide: resolve(__dirname, 'guide-content/index.html'),
      },
      output: {
        entryFileNames: (chunk) => chunk.name === 'guide'
          ? 'guide-content/assets/[name]-[hash].js'
          : 'assets/[name]-[hash].js',
        assetFileNames: (asset) => {
          const name = basename(asset.name || '')
          return guideImages.has(name) || name === 'guide.css'
            ? 'guide-content/assets/[name]-[hash][extname]'
            : 'assets/[name]-[hash][extname]'
        },
        onlyExplicitManualChunks: true,
        /**
         * 手动分包配置
         * 分离第三方库并按功能合并应用代码，避免循环依赖
         */
        manualChunks(id: string) {
          // Avoid a separate round trip for each small module on the shared layout.
          if (/\/src\/components\/(layout\/(AppLayout|AppHeader|AppSidebar|SidebarUsageSummary|AppearanceMenu)|common\/VipBadge)\.vue/.test(id)) {
            return 'console-layout'
          }
          if (/\/src\/(utils\/docUrl|composables\/useClipboard)\.ts$/.test(id)) return 'site-tools'
          if (/\/src\/components\/common\/(DateRangePicker|Select)\.vue/.test(id)) return 'table-controls'
          // Keep the virtualized grid and its controls in one round trip, off the dashboard.
          if (/\/src\/(components\/(common\/(Pagination|DataTable|SearchInput)|layout\/TablePageLayout)\.vue|composables\/use(TableSelection|PersistedPageSize)\.ts|utils\/tablePreferences\.ts)/.test(id)) return 'list-grid'
          if (/\/@tanstack\/(vue-virtual|virtual-core)\//.test(id)) return 'list-grid'
          if (/\/src\/(composables\/useStepUp\.ts|api\/totp\.ts|components\/auth\/TotpStepUpDialog\.vue)/.test(id)) return 'step-up'
          if (/\/src\/(composables\/useLocalizedGroups|api\/(groups|keys)|utils\/maskApiKey)\.ts$/.test(id)) return 'user-key-tools'
          // Keep admin breakdowns out of the ordinary dashboard's token chart.
          if (/\/src\/components\/charts\/(ModelDistributionChart|UserBreakdownSubTable)\.vue/.test(id)) return 'model-chart'
          if (/\/src\/components\/charts\/(Group|Endpoint)DistributionChart\.vue/.test(id)) return 'usage-charts'
          if (id.includes('/src/components/charts/TokenUsageTrend.vue')) return 'token-chart'
          if (/\/src\/(components\/common\/(GroupBadge|PlatformIcon|GroupOptionItem)\.vue|utils\/peak-rate\.ts)/.test(id)) return 'group-labels'
          if (/\/src\/components\/common\/(ConfirmDialog|BaseDialog|EmptyState|Toggle)\.vue/.test(id)) return 'dialog-controls'
          if (/\/src\/(components\/(account\/UsageProgressBar|common\/HelpTooltip)\.vue|utils\/(platformColors|proxyExpiry|formatters|floatingPanel)\.ts|constants\/platforms\.ts)/.test(id)) return 'account-display'
          if (/\/src\/api\/admin\/(index|accounts|groups|payment|affiliates)\.ts$/.test(id)) {
            return 'console-admin-api'
          }
          if (id.includes('node_modules')) {
            // The optional character renderer should never load with the dashboard.
            if (id.includes('/three/')) return 'home-three'

            // Vue 核心库
            if (
              id.includes('/vue/') ||
              id.includes('/vue-router/') ||
              id.includes('/pinia/') ||
              id.includes('/@vue/')
            ) {
              return 'vendor-vue'
            }

            // Excel is only used on export; never bundle it with everyday UI helpers.
            if (id.includes('/xlsx/')) {
              return 'vendor-xlsx'
            }

            if (id.includes('/@vueuse/')) {
              return 'vendor-ui'
            }

            // 图表库
            if (id.includes('/chart.js/') || id.includes('/vue-chartjs/') || id.includes('/@kurkle/color/')) {
              return 'vendor-chart'
            }

            // 国际化
            if (id.includes('/vue-i18n/') || id.includes('/@intlify/')) {
              return 'vendor-i18n'
            }

            // Stripe 仅在支付流程中按需加载，避免进入首页公共依赖。
            if (id.includes('/@stripe/stripe-js/')) {
              return 'vendor-stripe'
            }

            // Keep payment SDK side effects, Markdown and editors off public routes.
            if (id.includes('/@airwallex/')) return 'vendor-airwallex'
            if (id.includes('/axios/')) return 'vendor-http'
            if (id.includes('/marked/')) return 'vendor-markdown'
            if (id.includes('/dompurify/')) return 'vendor-sanitize'
            // Let Rollup share all other dependencies only between actual consumers.
          }

          // 应用代码：按入口点自动分包，不手动干预
          // 这样可以避免循环依赖，同时保持合理的 chunk 数量
        }
      }
    }
  },
    server: {
      host: '0.0.0.0',
      port: devPort,
      proxy: {
        '/api': {
          target: backendUrl,
          changeOrigin: true
        },
        '/v1': {
          target: backendUrl,
          changeOrigin: true
        },
        '/setup': {
          target: backendUrl,
          changeOrigin: true
        }
      }
    }
  }
})
