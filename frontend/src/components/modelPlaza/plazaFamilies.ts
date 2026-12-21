import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { BILLING_MODE_IMAGE, BILLING_MODE_VIDEO } from '@/constants/channel'
import { platformLabel } from '@/utils/platformColors'
import { effectiveRate } from './plazaCurrency'

// A routing platform can serve other providers' models through a compatible API.
// Classify the supplied catalog only. Do not infer additional models or prices.
const families: [string, RegExp][] = [
  ['anthropic', /claude|anthropic|sonnet|haiku|opus/i],
  ['openai', /gpt|codex|^o[134](?:[.-]|$)/i],
  ['grok', /grok/i],
  ['gemini', /gemini|gemma|nano[- ]?banana/i],
  ['zhipu', /zhipu|智谱|\bglm/i],
  ['minimax', /minimax|海螺/i],
  ['deepseek', /deepseek/i],
  ['kimi', /kimi|moonshot/i]
]

// Display order is independent of model-name matching precedence.
const first = ['openai', 'anthropic']
const order = [...first, ...families.map(([key]) => key).filter(key => !first.includes(key)), 'image', 'video']

function identify(name: string) {
  if (/生图|图片生成/.test(name)) return 'image'
  if (/视频生成/.test(name)) return 'video'
  return families.find(([, pattern]) => pattern.test(name))?.[0]
}

function modelFamily(model: PlazaModel, group: ModelPlazaGroup) {
  const id = model.name.split('/').pop() || model.name
  if (model.pricing?.billing_mode === BILLING_MODE_VIDEO) return 'video'
  if (model.pricing?.billing_mode === BILLING_MODE_IMAGE || /^(gpt-image-|dall-e-)/i.test(id)) return 'image'
  return identify(id) || identify(group.name) || model.platform || group.platform
}

export function familyLabel(key: string, t: (key: string) => string) {
  switch (key) {
    case 'anthropic': return 'Claude'
    case 'openai': return 'ChatGPT'
    case 'grok': return 'Grok'
    case 'gemini': return 'Gemini'
    case 'zhipu': return t('modelPlaza.zhipu')
    case 'minimax': return 'MiniMax'
    case 'image': return t('modelPlaza.images')
    case 'video': return t('modelPlaza.videos')
    default: return platformLabel(key)
  }
}

export function groupByFamily(groups: ModelPlazaGroup[]) {
  const catalog = new Map<string, ModelPlazaGroup[]>()
  for (const group of groups) {
    const buckets = new Map<string, PlazaModel[]>()
    for (const model of group.models) {
      const key = modelFamily(model, group)
      if (!buckets.has(key)) buckets.set(key, [])
      buckets.get(key)!.push(model)
    }
    if (!buckets.size) buckets.set(identify(group.name) || group.platform, [])
    for (const [key, models] of buckets) {
      if (!catalog.has(key)) catalog.set(key, [])
      catalog.get(key)!.push({ ...group, models })
    }
  }
  for (const list of catalog.values()) {
    list.sort((a, b) => effectiveRate(a) - effectiveRate(b) || a.name.localeCompare(b.name))
  }
  const rank = (key: string) => order.includes(key) ? order.indexOf(key) : order.length
  return [...catalog].sort(([a], [b]) => rank(a) - rank(b))
}
