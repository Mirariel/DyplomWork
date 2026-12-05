import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { getPortfolio, type Position } from '../../api'
import ExchangeSelector from '../../components/ExchangeSelector'
import PositionsTable from '../../components/PositionsTable'
import { fmt$, parseLeverage } from '../../lib/format'
import { DetailModal } from './DetailModal'
import { ALL, Spinner } from './shared'

// ─── Positions tab ─────────────────────────────────────────────────────────────

export function PositionsTab({ selectedExchange }: { selectedExchange: string }) {
  const [exchange, setExchange] = useState(selectedExchange)
  const { data, isLoading } = useQuery({ queryKey: ['portfolio'], queryFn: getPortfolio, refetchInterval: 10_000 })
  const positions: Position[] = data?.positions ?? []

  const [detail, setDetail] = useState<Position | null>(null)

  const filtered = exchange === ALL || !exchange
    ? positions
    : positions.filter((p) => p.exchange === exchange)

  const totalPnl = filtered.reduce((s, p) => s + p.pnl, 0)

  if (isLoading) return <Spinner />

  return (
    <div>
      {/* Header */}
      <div className="flex items-center justify-between px-4 py-3 border-b border-slate-700">
        <ExchangeSelector value={exchange} onChange={setExchange} className="!py-1.5 !text-xs" />
        <span className="text-sm text-slate-400">
          Total PnL:{' '}
          <span className={`font-semibold ${totalPnl >= 0 ? 'text-green-400' : 'text-red-400'}`}>
            {totalPnl >= 0 ? '+' : ''}{fmt$(totalPnl)}
          </span>
        </span>
      </div>

      <PositionsTable
        rows={filtered.map((p) => ({
          key: String(p.id),
          symbol: p.symbol,
          leverage: parseLeverage(p.leverage),
          exchange: p.exchange,
          side: p.side,
          tradeSize: p.trade_size,
          margin: p.margin,
          marginMode: p.margin_mode,
          entryPrice: p.entry_price,
          markPrice: p.mark_price,
          pnl: p.pnl,
        }))}
        onRowClick={(r) => {
          const pos = filtered.find((p) => String(p.id) === r.key)
          if (pos) setDetail(pos)
        }}
        emptyText="No open positions found."
      />

      {detail && (
        <DetailModal item={detail} exchange={detail.exchange} onClose={() => setDetail(null)} />
      )}
    </div>
  )
}
