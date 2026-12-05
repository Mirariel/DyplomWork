// Портфель: активи, позиції, історія, ключі бірж, ф'ючерси, спот-угоди.

import api from './client'

export interface UserAsset {
  id: number
  user_id: number
  asset_id: number
  exchange: string
  symbol: string
  quantity: number
  avg_buy_price: number
  current_price: number
  manually_set: boolean
  updated_at: string
}

export interface Position {
  id: number
  user_id: number
  asset_id: number
  exchange: string
  symbol: string
  side: string
  margin_mode: string
  entry_price: number
  mark_price: number
  quantity: number
  pnl: number
  leverage: string
  liq_price: number
  margin: number
  trade_size: number
  comment: string | null
  updated_at: string
}

export interface HistoryEntry {
  id: number
  user_id: number
  symbol: string
  exchange: string
  side: string        // LONG | SHORT
  margin_mode: string
  leverage: string
  entry_price: number
  exit_price: number
  quantity: number
  realized_pnl: number
  fee: number
  max_size: number    // position size in USD (notionalUsd from OKX, or qty×entry fallback)
  margin: number      // allocated margin = max_size / leverage (0 if leverage unknown)
  opened_at: string | null
  closed_at: string | null
  comment: string | null
  created_at: string
}

export interface HistoryResponse {
  data: HistoryEntry[]
  total: number
  limit: number
  offset: number
}

export interface Credential {
  id: number
  user_id: number
  exchange: string
  label: string
  api_key_hint: string
  has_passphrase: boolean
  is_demo: boolean // ключ Demo Trading (без реальних грошей)
  is_active: boolean
  last_sync_at: string | null
  last_sync_error: string | null
  created_at: string
}

export interface PortfolioSummary {
  assets: UserAsset[]
  positions: Position[]
  history: HistoryEntry[]
  total_value: number
}

export interface AddCredentialPayload {
  exchange: string
  label: string
  api_key: string
  api_secret: string
  passphrase?: string
  is_demo?: boolean
}

// LivePosition — position data from WS broadcast (not from DB)
export interface LivePosition {
  symbol: string
  side: string
  exchange: string
  margin_mode: string
  leverage: string
  entry_price: number
  mark_price: number
  liq_price: number
  quantity: number
  trade_size: number
  margin: number
  pnl: number
  pnl_pct: number
}

export const getPortfolio = () =>
  api.get<PortfolioSummary>('/portfolio').then((r) => r.data)

export const getHistory = (limit = 15, offset = 0, from?: string, to?: string, exchanges?: string) =>
  api.get<HistoryResponse>('/portfolio/history', {
    params: { limit, offset, ...(from ? { from } : {}), ...(to ? { to } : {}), ...(exchanges ? { exchanges } : {}) },
  }).then((r) => r.data)

export const getCredentials = () =>
  api.get<Credential[]>('/portfolio/credentials').then((r) => r.data)

export const addCredential = (data: AddCredentialPayload) =>
  api.post<Credential>('/portfolio/credentials', data).then((r) => r.data)

export const deleteCredential = (id: number) =>
  api.delete(`/portfolio/credentials/${id}`).then((r) => r.data)

export const updatePositionComment = (id: number, comment: string) =>
  api.patch<Position>(`/positions/${id}/comment`, { comment }).then((r) => r.data)

export const updateHistoryComment = (id: number, comment: string) =>
  api.patch<HistoryEntry>(`/history/${id}/comment`, { comment }).then((r) => r.data)

export const updateAssetPrice = (id: number, avg_buy_price: number, manually_set: boolean) =>
  api.patch(`/portfolio/assets/${id}/price`, { avg_buy_price, manually_set }).then((r) => r.data)

export interface FuturesPosition {
  id: number
  user_id: number
  exchange: string
  symbol: string
  side: 'LONG' | 'SHORT'
  size: number
  entry_price: number
  mark_price: number
  unrealized_pnl: number
  leverage: number
  margin_type: string
  margin: number
  margin_mode: string
  trade_size: number
  quantity: number
  synced_at: string
}

export interface FuturesResponse {
  positions: FuturesPosition[]
  total_unrealized_pnl: number
}

export const getFuturesPositions = (exchange?: string) =>
  api.get<FuturesResponse>('/futures/positions', {
    params: exchange ? { exchange } : {},
  }).then((r) => r.data)

export interface SpotTrade {
  id: number
  user_id: number
  exchange: string
  symbol: string
  side: 'buy' | 'sell'
  quantity: number
  price: number
  fee: number
  fee_asset: string
  traded_at: number // Unix ms
}

export interface SpotTradesResponse {
  trades: SpotTrade[]
}

export const getSpotTrades = (exchange?: string) =>
  api.get<SpotTradesResponse>('/spot-trades', {
    params: exchange ? { exchange } : {},
  }).then((r) => r.data)
