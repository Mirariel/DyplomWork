import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil } from 'lucide-react'
import { getPortfolio, type UserAsset } from '../../api'
import { fmt$, fmtPct, fmtQty, fmtUsdPrice } from '../../lib/format'
import { DetailModal } from './DetailModal'
import { EditPriceModal } from './EditPriceModal'
import { ALL, Spinner } from './shared'

// ─── Balances tab ─────────────────────────────────────────────────────────────

export function BalancesTab({ selectedExchange }: { selectedExchange: string }) {
  const qc = useQueryClient()
  const { data, isLoading } = useQuery({ queryKey: ['portfolio'], queryFn: getPortfolio })
  const assets: UserAsset[] = data?.assets ?? []

  const [detail, setDetail] = useState<UserAsset | null>(null)
  const [editPrice, setEditPrice] = useState<UserAsset | null>(null)

  const filtered = selectedExchange === ALL || !selectedExchange
    ? assets
    : assets.filter((a) => a.exchange === selectedExchange)

  const totalValue = filtered.reduce((s, a) => s + a.quantity * a.current_price, 0)

  if (isLoading) return <Spinner />

  return (
    <div>
      {/* Header row */}
      <div className="flex items-center justify-end px-4 py-3 border-b border-slate-700">
        <span className="text-sm text-slate-400">
          Total: <span className="text-white font-semibold">{fmt$(totalValue)}</span>
        </span>
      </div>

      {filtered.length === 0 ? (
        <p className="text-slate-500 text-sm p-6 text-center">No spot balances. Add API keys and run a sync.</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-xs text-slate-400 border-b border-slate-700">
                {['Asset', 'Exchange', 'Quantity', 'Avg Buy', 'Price', 'Value', 'PnL', ''].map((h) => (
                  <th key={h} className="px-4 py-3 text-left font-medium whitespace-nowrap">{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {filtered.map((a) => {
                const value = a.quantity * a.current_price
                const pnl = a.avg_buy_price > 0
                  ? (a.current_price - a.avg_buy_price) * a.quantity
                  : null
                const pnlPct = a.avg_buy_price > 0
                  ? ((a.current_price - a.avg_buy_price) / a.avg_buy_price) * 100
                  : null
                return (
                  <tr
                    key={a.id}
                    className="border-b border-slate-700/50 hover:bg-slate-700/40 transition-colors cursor-pointer"
                    onClick={() => setDetail(a)}
                  >
                    <td className="px-4 py-3 font-medium text-white">{a.symbol}</td>
                    <td className="px-4 py-3 text-slate-400 capitalize">{a.exchange}</td>
                    <td className="px-4 py-3 text-slate-300">{fmtQty(a.quantity)}</td>
                    <td className="px-4 py-3 text-slate-300">
                      {a.avg_buy_price > 0 ? fmtUsdPrice(a.avg_buy_price) : <span className="text-slate-600">—</span>}
                      {a.manually_set && <span className="ml-1 text-xs text-blue-400" title="Manually set">✎</span>}
                    </td>
                    <td className="px-4 py-3 text-slate-300">{fmtUsdPrice(a.current_price)}</td>
                    <td className="px-4 py-3 text-slate-200 font-medium">{fmt$(value)}</td>
                    <td className="px-4 py-3">
                      {pnl !== null ? (
                        <span className={`text-xs ${pnl >= 0 ? 'text-green-400' : 'text-red-400'}`}>
                          {pnl >= 0 ? '+' : ''}{fmt$(pnl)} ({fmtPct(pnlPct!)})
                        </span>
                      ) : <span className="text-slate-600 text-xs">—</span>}
                    </td>
                    <td className="px-4 py-3" onClick={(e) => e.stopPropagation()}>
                      <button
                        onClick={() => setEditPrice(a)}
                        className="text-slate-500 hover:text-blue-400 transition-colors p-1"
                        title="Edit entry price"
                      >
                        <Pencil size={13} />
                      </button>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}

      {detail && (
        <DetailModal
          item={detail}
          exchange={detail.exchange}
          onClose={() => setDetail(null)}
        />
      )}
      {editPrice && (
        <EditPriceModal
          asset={editPrice}
          onClose={() => setEditPrice(null)}
          onSaved={() => qc.invalidateQueries({ queryKey: ['portfolio'] })}
        />
      )}
    </div>
  )
}
