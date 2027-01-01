import type { AnnouncementAudience } from '@/types'
import { apiClient } from './client'

export const personalMenuIcons = ['users', 'gift', 'chat', 'sparkles', 'book', 'link', 'mail', 'badge'] as const
export type PersonalMenuIcon = (typeof personalMenuIcons)[number]

export interface PersonalMenuEntry {
  id: number
  title: string
  icon: PersonalMenuIcon
  audience: AnnouncementAudience
  mode: 'page' | 'popup' | 'link'
}

export interface PersonalMenuSummary extends PersonalMenuEntry {
  sort_order: number
  enabled: boolean
}

export interface PersonalMenuDetail extends PersonalMenuEntry {
  content: string
  url: string
  copy_text: string
  image_data: string
}

export type PersonalMenuItem = PersonalMenuSummary & PersonalMenuDetail
export type PersonalMenuInput = Omit<PersonalMenuItem, 'id'>

export function isPersonalMenuLink(value: string): boolean {
  if (Array.from(value).length > 2048 || !/^https:\/\/[^/?#@\\\s]+(?:[/?#]|$)/i.test(value) || /[\\\s]/.test(value)) {
    return false
  }
  try {
    const url = new URL(value)
    return url.protocol === 'https:' && !!url.hostname && !url.username && !url.password
  } catch {
    return false
  }
}

const adminPath = '/admin/personal-menu'

export const adminPersonalMenuAPI = {
  async list(): Promise<PersonalMenuSummary[]> {
    const { data } = await apiClient.get<PersonalMenuSummary[]>(adminPath)
    return data
  },
  async get(id: number): Promise<PersonalMenuItem> {
    const { data } = await apiClient.get<PersonalMenuItem>(adminPath + '/' + id)
    return data
  },
  async create(input: PersonalMenuInput): Promise<PersonalMenuItem> {
    const { data } = await apiClient.post<PersonalMenuItem>(adminPath, input)
    return data
  },
  async update(id: number, input: PersonalMenuInput): Promise<PersonalMenuItem> {
    const { data } = await apiClient.put<PersonalMenuItem>(adminPath + '/' + id, input)
    return data
  },
  async setEnabled(id: number, enabled: boolean): Promise<void> {
    await apiClient.patch(adminPath + '/' + id + '/enabled', { enabled })
  },
  async remove(id: number): Promise<void> {
    await apiClient.delete(adminPath + '/' + id)
  }
}

export const personalMenuAPI = {
  async list(): Promise<PersonalMenuEntry[]> {
    const { data } = await apiClient.get<PersonalMenuEntry[]>('/personal-menu')
    return data
  },
  async get(id: number): Promise<PersonalMenuDetail> {
    const { data } = await apiClient.get<PersonalMenuDetail>('/personal-menu/' + id)
    return data
  }
}
