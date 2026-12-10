// Аналітика, знімки портфеля, арбітраж, топ-символи, AI-порадник.

import api from './client'

export interface TradeSummary {
  total_trades: number
  winning_trades: number
  losing_trades: number
  winrate: number
  total_realized_pnl: number
  avg_pnl: number
  best_trade: number
  worst_trade: number
  avg_win: number
  avg_loss: number
  profit_factor: number
  total_fees: number
}

export interface CoinPerformance {
  symbol: string
  exchange: string
  total_trades: number
  winning_trades: number
  winrate: number
  total_pnl: number
  avg_pnl: number
  best_trade: number
  worst_trade: number
}

export interface Snapshot {
  id: number
  user_id: number
  total_value: number
  spot_value: number
  futures_pnl: number
  snapshot_at: string  // ISO datetime e.g. "2026-06-23T14:00:00Z"
}

export interface ChartPoint {
  recorded_at: string  // ISO datetime, 15-min bucketed
  value: number
}

export interface ArbitrageOpportunity {
  symbol: string
  /** CoinGecko id токена (ELON → dogelon-mars), якщо визначено */
  coin_id?: string
  /** Повна назва токена */
  coin_name?: string
  /** Токен на обох біржах визначено за coin_id / контрактом, а не лише за ціною */
  verified: boolean
  /** Інші токени з тим самим тікером на інших біржах (не порівнюються) */
  other_tokens?: { coin_id?: string; coin_name?: string; exchanges: string[] }[]
  buy_exchange: string
  buy_price: number
  sell_exchange: string
  sell_price: number
  spread_usd: number
  spread_pct: number
  /** Ціни розходяться в рази без більшості — найімовірніше, різні токени з одним тікером */
  mismatch: boolean
  /** Біржі, де під цим тікером, судячи з ціни, інший токен (у спреді не враховані) */
  excluded?: { exchange: string; price: number }[]
}

export const getSummary = (days = 0, exchange = '', from?: string, to?: string) =>
  api.get<TradeSummary>('/analytics/summary', {
    params: {
      ...(days > 0 ? { days } : {}),
      ...(exchange ? { exchange } : {}),
      ...(from ? { from } : {}),
      ...(to ? { to } : {}),
    },
  }).then((r) => r.data)

export const getCoins = () =>
  api.get<CoinPerformance[]>('/analytics/coins').then((r) => r.data)

export const getSnapshots = (params: {
  days?: number
  hours?: number
  from?: string
  to?: string
} = {}) =>
  api.get<Snapshot[]>('/analytics/snapshots', { params }).then((r) => r.data)

export const getPortfolioChart = (
  range = '7d',
  exchange = 'all',
  from?: string,
  to?: string,
) =>
  api.get<ChartPoint[]>('/analytics/chart', {
    params: { range, exchange, ...(from && to ? { from, to } : {}) },
  }).then((r) => r.data)

export const takeSnapshot = () =>
  api.post('/analytics/snapshot').then((r) => r.data)

export const getArbitrage = (minSpread?: number) =>
  api.get<ArbitrageOpportunity[]>('/analytics/arbitrage', {
    params: minSpread !== undefined ? { min_spread: minSpread } : {},
  }).then((r) => r.data)

export const getTopSymbols = () =>
  api.get<string[]>('/market/top-symbols').then((r) => r.data)

export interface AIMessage {
  role: 'user' | 'assistant'
  content: string
}

export const askAI = (message: string, history: AIMessage[]) =>
  api.post<{ reply: string }>('/ai/ask', { message, history }).then((r) => r.data)
