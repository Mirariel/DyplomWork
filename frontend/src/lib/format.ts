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

/**
 * Скільки знаків після коми потрібно, щоб ціна не перетворилась на 0.00:
 * 2 від 100, 4 від 1, а нижче 1 — до 4 значущих цифр після нулів
 * (0.000123 → 7, 0.000000005 → 12), щонайменше 6, щонайбільше 18.
 */
export function priceDecimals(n: number): number {
  const abs = Math.abs(n)
  if (!abs || !isFinite(abs)) return 2
  if (abs >= 100) return 2
  if (abs >= 1) return 4
  return Math.min(18, Math.max(6, Math.ceil(-Math.log10(abs)) + 3))
}

/** Price with thousands separators; tiny prices keep their significant digits. Trailing zeros trimmed to 2. */
export function fmtPrice(n: number): string {
  if (!n || !isFinite(n)) return '0'
  const s = n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: priceDecimals(n) })
  return s.replace(/(\.\d{2}\d*?)0+$/, '$1')
}

/** Ціна в доларах: $65,432.10, $0.000000005. Для сум і PnL — fmt$. */
export const fmtUsdPrice = (n: number) =>
  `${n < 0 ? '-' : ''}$${fmtPrice(Math.abs(n ?? 0))}`

/** Ціна для поля вводу і тіла ордера: без роздільників тисяч, з потрібною точністю. */
export function priceInput(n: number): string {
  if (!n || !isFinite(n)) return ''
  return n.toFixed(priceDecimals(n)).replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '')
}

/** Кількість монет: до 8 знаків для дрібних, роздільники тисяч, без зайвих нулів. */
export function fmtQty(n: number): string {
  if (!n || !isFinite(n)) return '0'
  const abs = Math.abs(n)
  const dec = abs >= 1000 ? 2 : abs >= 1 ? 4 : Math.max(8, priceDecimals(n))
  return n.toLocaleString('en-US', { maximumFractionDigits: dec })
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
