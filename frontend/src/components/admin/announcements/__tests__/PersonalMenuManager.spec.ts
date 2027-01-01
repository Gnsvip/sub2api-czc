import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { adminPersonalMenuAPI as api, type PersonalMenuSummary } from '@/api/personalMenu'
import PersonalMenuManager from '../PersonalMenuManager.vue'

const { showError, fetchMenu } = vi.hoisted(() => ({ showError: vi.fn(), fetchMenu: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess: vi.fn() }) }))
vi.mock('@/stores/personalMenu', () => ({ usePersonalMenuStore: () => ({ fetchMenu }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({}) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const summary: PersonalMenuSummary = {
  id: 7, title: 'Group', audience: 'svip', icon: 'users', enabled: true, mode: 'page', sort_order: 12
}
const detail = {
  ...summary, content: '**Private**', copy_text: '123456', image_data: 'data:image/png;base64,AAAA', url: ''
}

async function mountManager() {
  const wrapper = mount(PersonalMenuManager, {
    global: {
      stubs: {
        BaseDialog: {
          props: ['show'],
          template: '<div v-if="show"><slot /><slot name="footer" /></div>'
        },
        Icon: true
      }
    }
  })
  await flushPromises()
  return wrapper
}

describe('Personal menu administration', () => {
  beforeEach(() => {
    vi.spyOn(api, 'list').mockResolvedValue([summary])
    vi.spyOn(api, 'get').mockResolvedValue(detail)
    vi.spyOn(api, 'create').mockResolvedValue(detail)
    vi.spyOn(api, 'update').mockResolvedValue(detail)
    vi.spyOn(api, 'setEnabled').mockResolvedValue(undefined)
    vi.spyOn(api, 'remove').mockResolvedValue(undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.clearAllMocks()
    vi.unstubAllGlobals()
  })

  it('defaults to SVIP and accepts a copyable group ID as the only content', async () => {
    const wrapper = await mountManager()
    expect(api.get).not.toHaveBeenCalled()
    await wrapper.get('button.btn-primary').trigger('click')
    await wrapper.get('[name="title"]').setValue('  New group  ')
    await wrapper.get('form').trigger('submit')
    expect(api.create).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('admin.personalMenu.requireContent')
    await wrapper.get('[name="copy_text"]').setValue('98765')
    await wrapper.get('[name="mode"]').setValue('popup')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.create).toHaveBeenCalledWith({
      title: 'New group', audience: 'svip', mode: 'popup', enabled: true, icon: 'users',
      content: '', image_data: '', copy_text: '98765', url: '', sort_order: 0
    })
    expect(fetchMenu).toHaveBeenCalledWith(true)
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('changes only the enabled flag without fetching or overwriting private fields', async () => {
    const wrapper = await mountManager()
    await wrapper.get('[role="switch"]').trigger('click')
    await flushPromises()
    expect(api.setEnabled).toHaveBeenCalledWith(summary.id, false)
    expect(api.get).not.toHaveBeenCalled()
    expect(api.update).not.toHaveBeenCalled()
    expect(api.list).toHaveBeenCalledTimes(2)
  })

  it('displays lower sort values first and requires confirmation before deleting', async () => {
    vi.mocked(api.list).mockResolvedValueOnce([
      summary, { ...summary, id: 8, title: 'First', sort_order: 1 }
    ])
    const wrapper = await mountManager()
    expect(wrapper.get('li').text()).toContain('First')
    await wrapper.get('li button[aria-label="common.delete"]').trigger('click')
    expect(api.remove).not.toHaveBeenCalled()
    const confirm = wrapper.findAll('button').find(button => button.text() === 'common.delete')
    await confirm!.trigger('click')
    await flushPromises()
    expect(api.remove).toHaveBeenCalledWith(8)
    expect(fetchMenu).toHaveBeenCalledWith(true)
    expect(wrapper.findAll('li')).toHaveLength(1)
  })

  it('rejects HTTP links and clears hidden data when saving an external link', async () => {
    const wrapper = await mountManager()
    await wrapper.get('li button.btn-secondary').trigger('click')
    await flushPromises()
    await wrapper.get('[name="audience"]').setValue('standard')
    await wrapper.get('[name="mode"]').setValue('link')
    await wrapper.get('[name="url"]').setValue('http://example.org/join')
    await wrapper.get('form').trigger('submit')
    expect(api.update).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('admin.personalMenu.invalidLink')
    await wrapper.get('[name="url"]').setValue('https://example.org/join')
    await wrapper.get('form').trigger('submit')
    expect(api.update).toHaveBeenCalledWith(7, {
      title: 'Group', audience: 'standard', mode: 'link', enabled: true, icon: 'users',
      content: '', image_data: '', copy_text: '', url: 'https://example.org/join', sort_order: 12
    })
  })

  it('blocks incomplete uploads and keeps an old image read out of the next draft', async () => {
    let finishRead!: () => void
    vi.stubGlobal('FileReader', class {
      result = detail.image_data
      onload!: () => void
      readAsDataURL() { finishRead = () => this.onload() }
    })
    vi.stubGlobal('Image', class {
      naturalWidth = 400
      naturalHeight = 400
      decode = vi.fn().mockResolvedValue(undefined)
    })
    const wrapper = await mountManager()
    await wrapper.get('button.btn-primary').trigger('click')
    await wrapper.get('[name="title"]').setValue('Group')
    await wrapper.get('[name="copy_text"]').setValue('123')
    const file = wrapper.get('input[type="file"]')
    Object.defineProperty(file.element, 'files', {
      value: [new File(['image'], 'qr.png', { type: 'image/png' })]
    })
    await file.trigger('change')
    await wrapper.get('form').trigger('submit')
    expect(api.create).not.toHaveBeenCalled()
    await wrapper.get('form + div button.btn-secondary').trigger('click')
    await wrapper.get('button.btn-primary').trigger('click')
    finishRead()
    await flushPromises()
    expect(wrapper.find('form img').exists()).toBe(false)
  })
})
