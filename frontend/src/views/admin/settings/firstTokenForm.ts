import type { FirstTokenDisconnect, StreamTimeoutSettings } from '@/api/admin/settings'

export const deadlineFields = ['seconds', 'high', 'budget', 'highBudget'] as const
type Field = typeof deadlineFields[number]
type Tier = Record<Field, number | ''> & { disconnect: FirstTokenDisconnect | '' }

export function emptyFirstTokenTier(): Tier {
  return { seconds: '', high: '', budget: '', highBudget: '', disconnect: '' }
}

export function firstTokenForm(settings?: StreamTimeoutSettings) {
  const p = settings?.first_token
  const split = p?.split_by_effort || p?.high_effort_timeout_seconds != null ||
    Object.keys(p?.group_high_effort_timeout_seconds ?? {}).length > 0
  const global: Tier = {
    seconds: p?.timeout_seconds ?? '',
    high: (split ? p?.high_effort_timeout_seconds : p?.timeout_seconds) ?? '',
    budget: p?.budget_seconds ?? '',
    highBudget: p?.high_effort_budget_seconds ?? '',
    disconnect: p?.disconnect_policy || 'before_first'
  }
  const groups: Record<string, Tier> = {}
  const ids = new Set([
    ...Object.keys(p?.group_timeout_seconds ?? {}),
    ...Object.keys(p?.group_high_effort_timeout_seconds ?? {}),
    ...Object.keys(p?.group_budget_seconds ?? {}),
    ...Object.keys(p?.group_high_effort_budget_seconds ?? {}),
    ...Object.keys(p?.group_disconnect_policy ?? {})
  ])
  for (const id of ids) {
    groups[id] = {
      seconds: p?.group_timeout_seconds?.[id] ?? '',
      high: (split ? p?.group_high_effort_timeout_seconds : p?.group_timeout_seconds)?.[id] ?? '',
      budget: p?.group_budget_seconds?.[id] ?? '',
      highBudget: p?.group_high_effort_budget_seconds?.[id] ?? '',
      disconnect: p?.group_disconnect_policy?.[id] ?? ''
    }
  }
  return {
    global, groups,
    retry: p?.retry_enabled ?? false,
    relay: p?.relay_enabled ?? false,
    defaults: {
      seconds: settings?.default_seconds ?? 75,
      high: settings?.high_effort_default_seconds ?? 150,
      passthrough: settings?.passthrough_default_seconds ?? 75,
      passthroughHigh: settings?.passthrough_high_effort_default_seconds ?? settings?.high_effort_default_seconds ?? 150
    }
  }
}

export function serializeFirstToken(form: ReturnType<typeof firstTokenForm>): NonNullable<StreamTimeoutSettings['first_token']> | undefined {
  if ([form.global, ...Object.values(form.groups)].some(row =>
    deadlineFields.some(field => {
      const seconds = row[field]
      return seconds !== '' && (!Number.isInteger(seconds) || seconds < 0 || seconds > 600)
    })
  )) return
  const groups = Object.entries(form.groups)
  const overrides = (field: Field) => {
    const result: Record<string, number> = {}
    for (const [id, row] of groups) {
      const value = row[field]
      if (value !== '') result[id] = value
    }
    return result
  }
  const disconnect: Record<string, FirstTokenDisconnect> = {}
  for (const [id, row] of groups) {
    if (row.disconnect) disconnect[id] = row.disconnect
  }
  const { global } = form
  return {
    split_by_effort: true,
    retry_enabled: form.retry,
    relay_enabled: form.relay,
    timeout_seconds: global.seconds === '' ? null : global.seconds,
    high_effort_timeout_seconds: global.high === '' ? null : global.high,
    budget_seconds: global.budget === '' ? null : global.budget,
    high_effort_budget_seconds: global.highBudget === '' ? null : global.highBudget,
    disconnect_policy: global.disconnect,
    group_timeout_seconds: overrides('seconds'),
    group_high_effort_timeout_seconds: overrides('high'),
    group_budget_seconds: overrides('budget'),
    group_high_effort_budget_seconds: overrides('highBudget'),
    group_disconnect_policy: disconnect
  }
}
