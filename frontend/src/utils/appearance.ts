export const modes = ['light', 'dark', 'system'] as const
export const accents = ['teal', 'blue', 'graphite'] as const
export type Mode = typeof modes[number]
export type Accent = typeof accents[number]

export function readAppearance() {
  const mode = localStorage.getItem('theme')
  const accent = localStorage.getItem('console-accent')
  return {
    mode: modes.find(value => value === mode) ?? 'system',
    accent: accents.find(value => value === accent) ?? 'teal'
  }
}

export function applyAppearance({ mode, accent } = readAppearance()) {
  const dark = mode === 'dark' || (mode === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
  document.documentElement.dataset.accent = accent
}

export function saveAppearance(mode: Mode, accent: Accent) {
  if (mode === 'system') localStorage.removeItem('theme')
  else localStorage.setItem('theme', mode)
  localStorage.setItem('console-accent', accent)
  applyAppearance({ mode, accent })
}
