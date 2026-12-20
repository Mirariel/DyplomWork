// Ордери, смарт-ордери, групи акаунтів.

import api from './client'

export interface Order {
  id: number
  user_id: number
  credential_id?: number
  bot_id?: number
  exchange: string
  symbol: string
  side: string
  category: string
  leverage: string
  type: string
  quantity: number
  price: number
  status: string
  exchange_order_id: string
  created_at: string
  updated_at: string
}

export interface PlaceOrderPayload {
  credential_id: number
  symbol: string
  side: string
  category: string
  type: string
  leverage?: string
  quantity?: number
  amount_pct?: number
  price?: number
  margin_mode?: 'cross' | 'isolated'
  reduce_only?: boolean
  take_profit?: number
  stop_loss?: number
}

export interface SmartOrder {
  id: number
  user_id: number
  credential_id?: number
  exchange: string
  symbol: string
  side: string
  category: string
  leverage: string
  quantity: number
  type: string // stop_loss | take_profit | trailing_stop (поле бекенду — "type")
  trigger_price: number
  callback_rate: number
  order_id?: number // прикріплений TP/SL: вмикається після виконання цього ордера
  status: string
  created_at: string
  updated_at: string
}

export interface CreateSmartOrderPayload {
  credential_id: number
  symbol: string
  side: string
  category: string
  leverage?: string
  quantity: number
  type: string // stop_loss | take_profit | trailing_stop | tp_sl
  trigger_price?: number
  callback_rate?: number
  take_profit?: number // лише tp_sl
  stop_loss?: number
  margin_mode?: 'cross' | 'isolated'
  reduce_only?: boolean
}

export interface CredentialGroup {
  id: number
  user_id: number
  name: string
  member_ids: number[]
  created_at: string
}

export interface CreateCredentialGroupPayload {
  name: string
  member_ids?: number[]
}

export const placeOrder = (data: PlaceOrderPayload) =>
  api.post<Order>('/orders', data).then((r) => r.data)

export const listOrders = (params?: { status?: string; credential_ids?: string }) =>
  api.get<Order[]>('/orders', { params }).then((r) => r.data)

export const getOrder = (id: number) =>
  api.get<Order>(`/orders/${id}`).then((r) => r.data)

export const cancelOrder = (id: number) =>
  api.delete(`/orders/${id}`).then((r) => r.data)

export const createSmartOrder = (data: CreateSmartOrderPayload) =>
  api.post<unknown>('/smart-orders', data).then((r) => r.data)

export const listSmartOrders = () =>
  api.get<SmartOrder[]>('/smart-orders').then((r) => r.data)

export const getSmartOrder = (id: number) =>
  api.get<SmartOrder>(`/smart-orders/${id}`).then((r) => r.data)

export const cancelSmartOrder = (id: number) =>
  api.delete(`/smart-orders/${id}`).then((r) => r.data)

export const listCredentialGroups = () =>
  api.get<CredentialGroup[]>('/credential-groups').then((r) => r.data)

export const createCredentialGroup = (data: CreateCredentialGroupPayload) =>
  api.post<CredentialGroup>('/credential-groups', data).then((r) => r.data)

export const deleteCredentialGroup = (id: number) =>
  api.delete(`/credential-groups/${id}`).then((r) => r.data)

export const setGroupMembers = (id: number, member_ids: number[]) =>
  api.put(`/credential-groups/${id}/members`, { member_ids }).then((r) => r.data)
