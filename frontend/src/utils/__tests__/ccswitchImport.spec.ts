import { realpathSync, writeFileSync } from 'node:fs'
import { dirname, isAbsolute } from 'node:path'
import { describe, expect, it } from 'vitest'
import {
  CC_SWITCH_USAGE_SCRIPT,
  GROK_CC_SWITCH_MODEL,
  OPENAI_CC_SWITCH_CODEX_MODEL,
  buildCcSwitchImportDeeplink
} from '@/utils/ccswitchImport'
import type { GroupPlatform } from '@/types'
import { detectInstallerTarget, installerLinks, isValidCCSwitchDownloadURL, type InstallerTarget } from '@/utils/ccswitchInstaller'

describe('CC Switch desktop installers', () => {
  it('accepts only blank or credential-free HTTPS download overrides', () => {
    expect(isValidCCSwitchDownloadURL('')).toBe(true)
    expect(isValidCCSwitchDownloadURL('https://downloads.example.org:8443/get?os=auto')).toBe(true)
    for (const url of [
      'http://dl.example.org/file', 'https:///file', '//example.org', 'javascript:alert(1)',
      'https://user:pw@dl.example.org', 'https://@example.org/', 'https://example.org:70000/',
      'https://dl.example.org/a b', 'https://dl.example.org/a\\b'
    ]) {
      expect(isValidCCSwitchDownloadURL(url)).toBe(false)
    }
  })

  it.each([
    ['Windows NT 10.0; Win64; x64', 'windows-x64'],
    ['Macintosh; Intel Mac OS X 10_15_7', 'macos'],
    ['X11; Linux x86_64', 'linux-x64'],
    ['X11; Linux aarch64', 'linux-arm64'],
    ['Linux; Android 13', ''],
    ['iPhone; CPU iPhone OS 16 like Mac OS X', ''],
    ['X11; CrOS x86_64', ''],
    ['unknown', '']
  ])('selects a desktop package or asks the user for %s', async (userAgent, target) => {
    expect(await detectInstallerTarget({ userAgent })).toBe(target)
  })

  it('uses client hints for Windows ARM and handles restricted browsers', async () => {
    const win = { platform: 'Win32', userAgent: 'Windows NT 10.0' }
    expect(await detectInstallerTarget({ ...win, userAgentData: {
      getHighEntropyValues: async () => ({ architecture: 'arm' })
    } })).toBe('windows-arm64')
    expect(await detectInstallerTarget({ ...win, userAgentData: {
      getHighEntropyValues: async () => { throw new Error('denied') }
    } })).toBe('windows-x64')
    expect(await detectInstallerTarget({ userAgent: 'Macintosh', platform: 'MacIntel', maxTouchPoints: 5 })).toBe('')
  })

  const github = 'https://github.com/farion1231/cc-switch/releases/download'
  it.each<[InstallerTarget, string]>([
    ['windows-x64', 'Windows.msi'],
    ['windows-arm64', 'Windows-arm64.msi'],
    ['macos', 'macOS.dmg'],
    ['linux-x64', 'Linux-x86_64.AppImage'],
    ['linux-arm64', 'Linux-arm64.AppImage']
  ])('keeps both download sources on the same version and platform for %s', (target, suffix) => {
    const asset = `v5.2.3/CC-Switch-v5.2.3-${suffix}`
    const primary = `https://dl.ccswitch.io/${asset}`
    const latest = `${github}/v5.2.4/CC-Switch-v5.2.4-${suffix}`
    const release = { version: '5.2.4', downloads: { [target]: latest } }
    const manifest = { version: '5.2.3', downloads: { [target]: primary }, github: release }
    expect(installerLinks(target, manifest)).toEqual({
      primary, github: `${github}/${asset}`
    })
    const pkg = { version: '5.2.2', size: 12345 }
    const local = { [target]: pkg }
    const filename = `CC-Switch-v5.2.2-${suffix}`
    expect(installerLinks(target, { ...manifest, local })).toEqual({
      local: { ...pkg, filename }, primary, github: `${github}/${asset}`
    })
    expect(installerLinks(target, { version: '', downloads: {}, local })).toEqual({
      local: { ...pkg, filename },
      primary: `https://dl.ccswitch.io/v5.2.2/${filename}`,
      github: `${github}/v5.2.2/${filename}`
    })
    expect(installerLinks(target, { ...manifest, downloads: {} })).toEqual({ primary: latest, github: null })
    expect(installerLinks(target, { version: '', downloads: {}, github: release })).toEqual({
      primary: latest, github: null
    })
    const fallback = { primary: `${github}/v4.0.65/CC-Switch-v4.0.65-${suffix}`, github: null }
    expect(installerLinks(target, null)).toEqual(fallback)
    expect(installerLinks(target, { version: '5.2.3', downloads: {} })).toEqual(fallback)
    expect(installerLinks(target, { version: '', downloads: {}, github: { version: '5.2.4', downloads: {} } })).toEqual(fallback)
  })

  it('rejects malformed versions, redirects, untrusted hosts and mismatched packages', () => {
    const url = 'https://dl.ccswitch.io/v5.2.3/CC-Switch-v5.2.3-Windows-arm64.msi'
    const fallback = installerLinks('windows-arm64', null)
    for (const pkg of [
      { version: '5.2.3?redirect=1', size: 12 },
      { version: '5.2.3', size: 0 },
      { version: '5.2.3', size: 1.5 },
    ]) {
      expect(installerLinks('windows-arm64', {
        version: '', downloads: {}, local: { 'windows-arm64': pkg },
      })).toEqual(fallback)
    }
    for (const [version, bad] of [
      ['5.2.3-beta', url.replace(/5\.2\.3/g, '5.2.3-beta')],
      ['5.2.3', url + '?redirect=1'],
      ['5.2.3', url.replace('ccswitch.io', 'ccswitch.io.invalid')],
      ['5.2.3', 'javascript:alert(1)'],
      ['5.2.3', url.replace('-arm64', '')],
      ['5.2.4', url]
    ]) {
      expect(installerLinks('windows-arm64', { version, downloads: { 'windows-arm64': bad } })).toEqual(fallback)
    }
  })

  it('only accepts an exact asset from the CC Switch GitHub repository', () => {
    const url = `${github}/v5.2.4/CC-Switch-v5.2.4-Windows-arm64.msi`
    for (const [version, bad] of [
      ['5.2.4-rc', url.replace(/5\.2\.4/g, '5.2.4-rc')],
      ['5.2.4', url.replace('farion1231', 'other-owner')],
      ['5.2.4', url.replace('github.com', 'github.com.invalid')],
      ['5.2.4', url + '?redirect=1'],
      ['5.2.4', url.replace('-arm64', '')],
      ['5.2.5', url]
    ]) {
      expect(installerLinks('windows-arm64', {
        version: '', downloads: {}, github: { version, downloads: { 'windows-arm64': bad } }
      })).toEqual(installerLinks('windows-arm64', null))
    }
  })
})

function paramsFromDeeplink(deeplink: string): URLSearchParams {
  const query = deeplink.split('?')[1] || ''
  return new URLSearchParams(query)
}

describe('ccswitchImport utils', () => {
  it('defaults OpenAI CC Switch imports to the current Codex model', () => {
    expect(OPENAI_CC_SWITCH_CODEX_MODEL).toBe('gpt-6.3-astra')
  })

  it('defaults Grok Build imports to the current Grok model', () => {
    expect(GROK_CC_SWITCH_MODEL).toBe('grok-4.5')
  })

  const baseInput = {
    baseUrl: 'https://api.example.com',
    providerName: 'Sub2API',
    apiKey: 'sk-test',
    usageScript: 'return true'
  }

  it.each(['tools', 'pasted'] as const)('exports the %s HTTP profile for loopback client CI', (mode) => {
    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput,
      baseUrl: 'http://127.0.0.1:1',
      apiKey: 'sk-loopback-only',
      platform: 'openai',
      clientType: 'codex-http',
      codexLongSession: mode
    }))
    const { config } = JSON.parse(atob(params.get('config') || '')) as { config: string }
    const [root, provider] = config.split('[model_providers.sub2api]\n')
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(root).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(root).toContain('\nmodel_reasoning_effort = "medium"\n')
    expect(provider).not.toContain('model_reasoning_effort')
    expect(root).toContain('model_auto_compact_token_limit = 18000\n')
    if (mode === 'tools') {
      expect(provider).toContain('capabilities.remote_compaction = "v2"\n')
    } else {
      expect(config).not.toContain('remote_compaction')
    }
    expect(provider).toContain('request_max_retries = 0\n')
    expect(provider).toContain('stream_max_retries = 0\n')
    expect(provider).toContain('base_url = "http://127.0.0.1:1"')
    expect(provider).toContain('experimental_bearer_token = "sk-loopback-only"')
    expect(provider).toContain('supports_websockets = false')

    const fixture = process.env.CODEX_CC_TEST_CONFIG
    if (fixture) {
      const output = mode === 'tools' ? fixture : `${fixture}.pasted`
      const temp = process.env.RUNNER_TEMP
      if (!temp || !isAbsolute(output) || realpathSync(dirname(output)) !== realpathSync(temp)) {
        throw new Error('The Codex loopback fixture must be a file directly under RUNNER_TEMP')
      }
      writeFileSync(output, config, { flag: 'wx', mode: 0o600 })
    }
  })

  it.each([
    { platform: 'openai', clientType: 'codex-http', codexLongSession: 'default' },
    { platform: 'openai', clientType: 'codex-websocket', codexLongSession: 'tools' },
    { platform: 'openai', clientType: 'codex-websocket', codexLongSession: 'pasted' },
    { platform: 'composite', clientType: 'codex-http', codexLongSession: 'tools' },
    { platform: 'composite', clientType: 'codex-http', codexLongSession: 'pasted' },
    { platform: 'composite', clientType: 'codex-websocket', codexLongSession: 'default' }
  ] as const)('preserves default settings on $platform $clientType without eligible opt-in', (selection) => {
    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({ ...baseInput, ...selection }))
    const { config } = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(config.split('[model_providers.')[0]).toContain('\nmodel_reasoning_effort = "medium"\n')
    expect(config).not.toContain('model_auto_compact_token_limit')
    expect(config).not.toContain('remote_compaction')
    expect(config).not.toContain('request_max_retries')
    expect(config).not.toContain('stream_max_retries')
    const unmodified = buildCcSwitchImportDeeplink({ ...baseInput, ...selection, codexLongSession: undefined })
    expect(params.toString()).toBe(paramsFromDeeplink(unmodified).toString())
  })

  it.each([
    ['https://api.example.com', 'https://api.example.com'],
    ['https://api.example.com/', 'https://api.example.com'],
    ['https://api.example.com/v1', 'https://api.example.com/v1'],
    ['https://api.example.com/v1/', 'https://api.example.com/v1']
  ])('keeps Codex imports on the configured endpoint for base URL %s', (baseUrl, endpoint) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl,
        platform: 'openai',
        clientType: 'claude'
      })
    )

    expect(params.get('resource')).toBe('provider')
    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe(endpoint)
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(atob(params.get('usageScript') || '')).toBe(baseInput.usageScript)
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(params.get('configFormat')).toBe('json')
    expect(payload.config).toContain(`base_url = "${endpoint}"`)
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.config.split('[model_providers.')[0]).toContain('web_search = "live"')
    expect(payload.config).toContain('requires_openai_auth = false')
    expect(payload.config).not.toContain('supports_websockets')
    expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
    expect(payload.config).toContain('"x-openai-actor-authorization" = "local-image-extension"')
    // Global feature choices are preserved by CC Switch, not imported per provider.
    expect(payload.config).not.toContain('[features]')
  })

  it('encodes embedded Codex configuration as UTF-8 and escapes TOML strings', () => {
    const apiKey = 'sk-"test\\key'
    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput,
      apiKey,
      baseUrl: 'https://example.com/网关',
      platform: 'openai',
      clientType: 'claude'
    }))
    const bytes = Uint8Array.from(atob(params.get('config') || ''), (char) => char.charCodeAt(0))
    const payload = JSON.parse(new TextDecoder().decode(bytes)) as { config: string }
    expect(payload.config).toContain('base_url = "https://example.com/网关"')
    expect(payload.config).toContain(`experimental_bearer_token = ${JSON.stringify(apiKey)}`)
    expect(params.get('apiKey')).toBe(apiKey)
  })

  it.each([
    'https://api.example.com',
    'https://api.example.com/',
    'https://api.example.com/v1',
    'https://api.example.com/v1/'
  ])('imports Grok Build with one /v1 suffix for base URL %s', (baseUrl) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl,
        platform: 'grok',
        clientType: 'claude'
      })
    )

    expect(params.get('app')).toBe('grokbuild')
    expect(params.get('endpoint')).toBe('https://api.example.com/v1')
    expect(params.get('model')).toBe(GROK_CC_SWITCH_MODEL)
    expect(params.has('config')).toBe(false)
  })

  it.each([
    { platform: 'anthropic' as GroupPlatform, clientType: 'claude' as const, app: 'claude' },
    { platform: 'kimi' as GroupPlatform, clientType: 'claude' as const, app: 'claude' }
  ])('does not add a model parameter for $platform imports', ({ platform, clientType, app }) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform,
        clientType
      })
    )

    expect(params.get('app')).toBe(app)
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('keeps Antigravity imports on the selected client endpoint without a model parameter', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'antigravity',
        clientType: 'gemini'
      })
    )

    expect(params.get('app')).toBe('gemini')
    expect(params.get('endpoint')).toBe(`${baseInput.baseUrl}/antigravity`)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Claude Code when Claude Code is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'claude'
      })
    )

    expect(params.get('app')).toBe('claude')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Gemini CLI when Gemini CLI is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'gemini'
      })
    )

    expect(params.get('app')).toBe('gemini')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Codex over HTTP when Codex is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl: 'https://api.example.com/',
        platform: 'composite',
        clientType: 'codex-http'
      })
    )

    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe('https://api.example.com')
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(payload.config).toContain('base_url = "https://api.example.com"')
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.config).toContain('wire_api = "responses"')
    expect(payload.config).toContain('\nsupports_websockets = false\n')
    expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
  })
})

describe('CC Switch usage script', () => {
  // Mirrors CC Switch: substitute the template vars as text, evaluate, read request.url.
  function usageUrlFor(baseUrl: string): string {
    const script = CC_SWITCH_USAGE_SCRIPT.split('{{baseUrl}}').join(baseUrl).split('{{apiKey}}').join('sk-test')
    // eslint-disable-next-line no-new-func
    const config = new Function(`return ${script}`)() as { request: { url: string } }
    return config.request.url
  }

  it.each([
    'https://api.example.com',
    'https://api.example.com/',
    'https://api.example.com/v1',
    'https://api.example.com/v1/'
  ])('queries exactly one /v1/usage for base URL %s', (baseUrl) => {
    expect(usageUrlFor(baseUrl)).toBe('https://api.example.com/v1/usage')
  })

  it('works against the endpoint every platform import stores', () => {
    for (const platform of ['anthropic', 'openai', 'grok', 'gemini'] as GroupPlatform[]) {
      const endpoint = paramsFromDeeplink(
        buildCcSwitchImportDeeplink({
          baseUrl: 'https://api.example.com',
          platform,
          clientType: platform === 'gemini' ? 'gemini' : 'claude',
          providerName: 'Sub2API',
          apiKey: 'sk-test',
          usageScript: CC_SWITCH_USAGE_SCRIPT
        })
      ).get('endpoint') as string
      expect(usageUrlFor(endpoint)).toBe('https://api.example.com/v1/usage')
    }
  })
})
