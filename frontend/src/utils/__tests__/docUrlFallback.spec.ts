import { describe, expect, it } from 'vitest'
import { DEFAULT_DOCUMENTATION_URL, resolveDocumentationUrl } from '@/utils/docUrl'

describe('resolveDocumentationUrl', () => {
  it('uses the same-host guide when doc_url is absent or unsafe', () => {
    expect(resolveDocumentationUrl()).toBe('/guide')
    expect(resolveDocumentationUrl('  ')).toBe('/guide')
    expect(resolveDocumentationUrl('javascript:alert(1)')).toBe('/guide')
    expect(resolveDocumentationUrl('//other.example/guide')).toBe('/guide')
    expect(DEFAULT_DOCUMENTATION_URL).toBe('/guide')
  })

  it('keeps a valid configured external documentation URL', () => {
    expect(resolveDocumentationUrl('https://docs.example.test/help?q=1')).toBe(
      'https://docs.example.test/help?q=1'
    )
  })

  const site = { publicSettingsLoaded: true, whiteLabelEnabled: true, whiteLabelCustomGuide: false }
  it.each([
    undefined, '', 'javascript:alert(1)', '//other.example/guide',
    'https://www.AIFXO.com/guide', 'https://%61ifxo.com/help',
    'https://docs.example.test/guide-content/index.html',
    'https://docs.example.test//%67uide-content/',
    window.location.origin + '/guide#support',
  ])('never falls back to a bundled tutorial in white-label mode (%s)', (url) => {
    expect(resolveDocumentationUrl(url, site)).toBe('')
    expect(resolveDocumentationUrl(url, { ...site, whiteLabelCustomGuide: true })).toBe('/guide')
  })

  it('keeps an external site guide ahead of local chapters and waits for the site policy', () => {
    const url = 'https://docs.example.test/guide'
    expect(resolveDocumentationUrl(url, { ...site, whiteLabelCustomGuide: true })).toBe(url)
    expect(resolveDocumentationUrl(url, { ...site, publicSettingsLoaded: false })).toBe('')
    expect(resolveDocumentationUrl('', { ...site, whiteLabelEnabled: false })).toBe('/guide')
  })
})
