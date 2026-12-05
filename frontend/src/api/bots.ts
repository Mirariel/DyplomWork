// Grid- і DCA-боти.

import api from './client'

export interface Bot {
  id: number
  user_id: number
  credential_id?: number
  exchange: string
  symbol: string
  category: string
  status: string
  price_low: number
  price_high: number
  grids: number
  qty_per_grid: number
  total_profit: number
  error_message?: string
  created_at: string
  updated_at: string
  grid_levels?: GridLevel[]
}

export interface GridLevel {
  id: number
  bot_id: number
  level: number
  price: number
  entry_price?: number
  side: string
  status: string
  exchange_order_id?: string
  attempts: number
  last_error?: string
}

export interface CreateBotPayload {
  credential_id?: number
  exchange: string
  symbol: string
  category: string
  price_low: number
  price_high: number
  grids: number
  qty_per_grid: number
}

export interface DCABot {
  id: number
  user_id: number
  credential_id?: number
  exchange: string
  symbol: string
  category: string
  amount_usd: number
  interval_hours: number
  status: string
  total_invested: number
  total_quantity: number
  next_buy_at: string
  created_at: string
  updated_at: string
}

export interface CreateDCAPayload {
  credential_id?: number
  exchange: string
  symbol: string
  category: string
  amount_usd: number
  interval_hours: number
}

export const createBot = (data: CreateBotPayload) =>
  api.post<Bot>('/bots', data).then((r) => r.data)

export const listBots = () =>
  api.get<Bot[]>('/bots').then((r) => r.data)

// API: { bot, grids } — збираємо в Bot з grid_levels
export const getBot = (id: number) =>
  api
    .get<{ bot: Bot; grids: GridLevel[] }>(`/bots/${id}`)
    .then((r) => ({ ...r.data.bot, grid_levels: r.data.grids ?? [] }))

export const startBot = (id: number) =>
  api.post(`/bots/${id}/start`).then((r) => r.data)

export const stopBot = (id: number) =>
  api.post(`/bots/${id}/stop`).then((r) => r.data)

export const deleteBot = (id: number) =>
  api.delete(`/bots/${id}`).then((r) => r.data)

export const createDCA = (data: CreateDCAPayload) =>
  api.post<DCABot>('/dca', data).then((r) => r.data)

export const listDCA = () =>
  api.get<DCABot[]>('/dca').then((r) => r.data)

export const getDCA = (id: number) =>
  api.get<DCABot>(`/dca/${id}`).then((r) => r.data)

export const startDCA = (id: number, buyNow = false) =>
  api.post(`/dca/${id}/start`, null, { params: buyNow ? { buy_now: true } : {} }).then((r) => r.data)

export const stopDCA = (id: number) =>
  api.post(`/dca/${id}/stop`).then((r) => r.data)

export const deleteDCA = (id: number) =>
  api.delete(`/dca/${id}`).then((r) => r.data)
