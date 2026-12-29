import type { CcSwitchInstallers } from '@/api/user'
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

export function installerUrl(target: InstallerTarget, manifest: CcSwitchInstallers | null): string {
  const suffix = installerTargets[target].suffix
  const version = manifest?.version
  if (version && /^\d{1,9}\.\d{1,9}\.\d{1,9}$/.test(version)) {
    const url = `https://dl.ccswitch.io/v${version}/CC-Switch-v${version}-${suffix}`
    if (manifest?.downloads?.[target] === url) return url
  }
  // A cold cache or an unavailable package must not switch OS or CPU.
  // Use the same package from a known official release, never a download page.
  const tag = 'v4.0.65'
  return `https://github.com/farion1231/cc-switch/releases/download/${tag}/CC-Switch-${tag}-${suffix}`
}
