import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import AnnouncementTargetingEditor from '../AnnouncementTargetingEditor.vue'
import type { AnnouncementTargeting } from '@/types'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/common/GroupSelector.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/Select.vue', () => ({ default: { template: '<div />' } }))

describe('Announcement audience', () => {
  it('keeps the audience independent of the extra filters when editing a legacy announcement', async () => {
    const modelValue: AnnouncementTargeting = {
      any_of: [{ all_of: [{ type: 'balance', operator: 'gte', value: 10 }] }]
    }
    const wrapper = mount(AnnouncementTargetingEditor, {
      props: { modelValue, groups: [] },
      global: { stubs: { Icon: true } }
    })
    const latest = () => wrapper.emitted('update:modelValue')!.at(-1)![0] as AnnouncementTargeting
    const audience = (value: string) => wrapper.get<HTMLInputElement>(
      'input[name="announcement-audience"][value="' + value + '"]'
    )
    expect(audience('all').element.checked).toBe(true)
    await audience('svip').setValue()
    expect(latest()).toEqual({ ...modelValue, audience: 'svip' })
    await wrapper.setProps({ modelValue: latest() })
    await wrapper.get('input[name="announcement-targeting-mode"][value="all"]').setValue()
    expect(latest()).toEqual({ audience: 'svip', any_of: [] })
    await wrapper.setProps({ modelValue: latest() })
    await wrapper.get('input[name="announcement-targeting-mode"][value="custom"]').setValue()
    expect(latest().audience).toBe('svip')
    expect(latest().any_of).toHaveLength(1)
    wrapper.unmount()
  })
})
