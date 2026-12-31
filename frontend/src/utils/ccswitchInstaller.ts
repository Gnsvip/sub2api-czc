import type { CcSwitchInstallers, CcSwitchLocalInstaller, CcSwitchRelease } from '@/api/user'
import { detectMobileDevice } from './device'

export type InstallerTarget = keyof CcSwitchInstallers['downloads']

export const installerTargets = {
  'windows-x64': { label: 'Windows x64', suffix: 'Windows.msi' },
  'windows-arm64': { label: 'Windows ARM64', suffix: 'Windows-arm64.msi' },
  macos: { label: 'macOS', suffix: 'macOS.dmg' },
  'linux-x64': { label: 'Linux x64', suffix: 'Linux-x86_64.AppImage' },
  'linux-arm64': { label: 'Linux ARM64', suffix: 'Linux-arm64.AppImage' }
} satisfies Record<InstallerTarget, { label: string, suffix: string }>

interface Device {
  userAgent: string
  platform?: string
  maxTouchPoints?: number
  userAgentData?: {
    mobile?: boolean
    platform?: string
    getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string }>
  }
}

export async function detectInstallerTarget(device: Device): Promise<InstallerTarget | ''> {
  if (detectMobileDevice({ navigator: device }) || /CrOS/i.test(device.userAgent)) return ''
  const hints = device.userAgentData
  const platform = hints?.platform || device.platform || device.userAgent
  if (/Mac/i.test(platform)) return 'macos'
  const os = /Win/i.test(platform) ? 'windows' : /Linux/i.test(platform) ? 'linux' : ''
  if (!os) return ''
  let arm = /aarch64|arm64/i.test(device.userAgent + ' ' + platform)
  try {
    const info = await hints?.getHighEntropyValues?.(['architecture'])
    if (info?.architecture) arm = /^arm/i.test(info.architecture)
  } catch {
    // Some browsers withhold processor hints. Keep the manual selector available.
  }
  return `${os}-${arm ? 'arm64' : 'x64'}`
}

const official = 'https://dl.ccswitch.io'
const github = 'https://github.com/farion1231/cc-switch/releases/download'

// An empty override selects the official release. Custom links are only opened
// by a user gesture and never participate in automatic release detection.
export function isValidCCSwitchDownloadURL(value: string): boolean {
  if (value === '') return true
  if (typeof value !== 'string' || !/^https:\/\/[^/?#]/i.test(value) || /[\s\\]/.test(value)) return false
  if (/^https:\/\/[^/?#]*@/i.test(value)) return false
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'https:' && !!parsed.hostname && !parsed.username && !parsed.password
  } catch {
    return false
  }
}

function validVersion(version: unknown): version is string {
  return typeof version === 'string' && /^\d{1,9}\.\d{1,9}\.\d{1,9}$/.test(version)
}

function installerName(version: string, target: InstallerTarget): string {
  return `CC-Switch-v${version}-${installerTargets[target].suffix}`
}

function assetPath(version: string, target: InstallerTarget): string {
  return `v${version}/${installerName(version, target)}`
}

function verifiedAsset(
  release: CcSwitchRelease | null | undefined,
  target: InstallerTarget,
  origin: string
): string | null {
  const version = release?.version
  if (!validVersion(version)) return null
  const asset = assetPath(version, target)
  return release?.downloads?.[target] === `${origin}/${asset}` ? asset : null
}

export function installerLinks(
  target: InstallerTarget,
  manifest: CcSwitchInstallers | null
): { primary: string; github: string | null; local?: CcSwitchLocalInstaller & { filename: string } } {
  const asset = verifiedAsset(manifest, target, official)
  const local = manifest?.local?.[target]
  if (local && validVersion(local.version) && Number.isSafeInteger(local.size) && local.size > 0) {
    // A verified local release can outlive both remote metadata caches.
    // Never accept a filename or URL from the local package metadata.
    const fallback = asset ?? assetPath(local.version, target)
    return {
      local: { version: local.version, size: local.size, filename: installerName(local.version, target) },
      primary: `${official}/${fallback}`,
      github: `${github}/${fallback}`,
    }
  }
  if (asset) {
    return { primary: `${official}/${asset}`, github: `${github}/${asset}` }
  }
  // The latest GitHub release may differ from the mirror while a rollout is in progress.
  const fallback = verifiedAsset(manifest?.github, target, github) ?? assetPath('4.0.65', target)
  return { primary: `${github}/${fallback}`, github: null }
}
