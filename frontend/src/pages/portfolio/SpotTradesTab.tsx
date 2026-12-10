import { useQuery } from '@tanstack/react-query'
import { getSpotTrades, type SpotTrade } from '../../api'
import { fmt$, fmtDateTime, fmtQty, fmtUsdPrice } from '../../lib/format'
import { ALL, Spinner, SideBadge } from './shared'

// ─── Spot Trades tab ─────────────────────────────────────────────────────────

export function SpotTradesTab({ selectedExchange }: { selectedExchange: string }) {
  const { data, isLoading } = useQuery({
    queryKey: ['spot-trades'],
    queryFn: () => getSpotTrades(),
    staleTime: 60_000,
  })
  const trades: SpotTrade[] = data?.trades ?? []

  const filtered = selectedExchange === ALL || !selectedExchange
    ? trades
    : trades.filter((t) => t.exchange === selectedExchange)

  if (isLoading) return <Spinner />

  return (
    <div>
      <div className="flex items-center justify-end px-4 py-3 border-b border-slate-700">
        <span className="text-xs text-slate-500">{filtered.length} trades</span>
      </div>

      {filtered.length === 0 ? (
        <p className="text-slate-500 text-sm p-6 text-center">
          No spot trades found. Run a full sync to import recent trades.
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-xs text-slate-400 border-b border-slate-700">
                {['Symbol', 'Exchange', 'Side', 'Qty', 'Price', 'Value', 'Fee', 'Date'].map((h) => (
                  <th key={h} className="px-4 py-3 text-left font-medium whitespace-nowrap">{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {filtered.map((t) => (
                <tr key={t.id} className="border-b border-slate-700/50 hover:bg-slate-700/40 transition-colors">
                  <td className="px-4 py-3 font-medium text-white">{t.symbol}</td>
                  <td className="px-4 py-3 text-slate-300 capitalize">{t.exchange}</td>
                  <td className="px-4 py-3"><SideBadge side={t.side} /></td>
                  <td className="px-4 py-3 text-slate-300">{fmtQty(t.quantity)}</td>
                  <td className="px-4 py-3 text-slate-300">{fmtUsdPrice(t.price)}</td>
                  <td className="px-4 py-3 text-slate-200 font-medium">{fmt$(t.quantity * t.price)}</td>
                  <td className="px-4 py-3 text-slate-400">
                    {t.fee > 0 ? `${fmtQty(t.fee)} ${t.fee_asset}` : '—'}
                  </td>
                  <td className="px-4 py-3 text-slate-400 whitespace-nowrap">{fmtDateTime(t.traded_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
