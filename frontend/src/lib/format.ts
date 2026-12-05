import type { TradeSummary } from '../api'

export const fmt$ = (v: number) =>
  `$${(v ?? 0).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`

export const fmtDate = (iso: string | null | undefined) => {
  if (!iso) return '\u2014'
  return new Date(iso).toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric' })
}

export function parseLeverage(lev: string): number {
  if (!lev) return 0
  const n = parseFloat(lev.replace('x', ''))
  return isNaN(n) ? 0 : n
}

/** Format percentage with sign, e.g. "+12.34%" or "-5.67%" */
export const fmtPct = (v: number) =>
  `${v >= 0 ? '+' : ''}${v.toFixed(2)}%`

/** Percentage without sign, e.g. "56.25%" (win rate, spread) */
export const fmtPercent = (v: number) => `${v.toFixed(2)}%`

/** Number with a fixed number of decimals and thousands separators: 1,234.50 */
export const fmtNum = (n: number, decimals = 2) =>
  n.toLocaleString('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals })

/** Price: up to 6 decimals below 1, 4 below 100, 2 above; trailing zeros trimmed to 2 */
export function fmtPrice(n: number): string {
  if (n === 0) return '0'
  const abs = Math.abs(n)
  const dec = abs < 1 ? 6 : abs < 100 ? 4 : 2
  const s = n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: dec })
  return s.replace(/(\.\d{2}\d*?)0+$/, '$1')
}

/** Date and time: "Dec 5, 14:30". ISO string or Unix ms; empty / zero date → "—" */
export function fmtDateTime(value: string | number | null | undefined): string {
  if (!value || value === '0001-01-01T00:00:00Z') return '—'
  return new Date(value).toLocaleString('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

/** ROI = pnl / initialMargin × 100. null if margin unknown. */
export function calcRoi(pnl: number, margin: number): number | null {
  if (!margin || margin <= 0) return null
  return (pnl / margin) * 100
}

/** Aggregate Risk/Reward ratio: avgWin / |avgLoss|. null if no losing trades. */
export function calcRR(summary: TradeSummary | null | undefined): number | null {
  if (!summary || !(summary.avg_loss < 0)) return null
  return summary.avg_win / Math.abs(summary.avg_loss)
}
