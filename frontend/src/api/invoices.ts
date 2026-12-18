import { apiClient } from './client'

export interface InvoiceBalance {
  enabled: boolean
  paid_fen: number
  reserved_fen: number
  available_fen: number
  minimum_fen: number
}

export interface InvoiceDetails {
  amount_fen: number
  email: string
  buyer_type: 'company' | 'personal'
  invoice_type: 'ordinary' | 'special'
  title: string
  tax_id: string
  remark: string
}

export type InvoiceTitle = Pick<InvoiceDetails, 'buyer_type' | 'title' | 'tax_id'>

export type InvoiceStatus = 'pending' | 'issued' | 'rejected'

export interface InvoiceRecord extends InvoiceDetails {
  id: number
  user_id: number
  fee_fen: number
  status: InvoiceStatus
  reply: string
  created_at: string
  reviewed_at?: string
}

interface InvoicePage {
  items: InvoiceRecord[]
  has_more: boolean
}

export const invoiceAPI = {
  balance: () => apiClient.get<InvoiceBalance>('/payment/invoices/balance'),
  titles: () => apiClient.get<InvoiceTitle[]>('/payment/invoices/titles'),
  apply: (data: InvoiceDetails & { request_id: string }) => apiClient.post('/payment/invoices', data),
  mine: (page: number) =>
    apiClient.get<InvoicePage>('/payment/invoices', { params: { page, page_size: 10 } }),
  list: (page: number, status: InvoiceStatus | '') =>
    apiClient.get<InvoicePage>('/admin/payment/invoices', { params: { status, page, page_size: 10 } }),
  review: (id: number, status: Exclude<InvoiceStatus, 'pending'>, reply: string) =>
    apiClient.post(`/admin/payment/invoices/${id}/review`, { status, reply })
}

export function invoiceMoney(fen: number): string {
  return '¥' + (fen / 100).toFixed(2)
}
