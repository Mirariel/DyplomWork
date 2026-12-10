import { X, ExternalLink } from 'lucide-react'
import { type Position, type UserAsset } from '../../api'
import PriceChart from '../../components/PriceChart'
import { fmt$, fmtUsdPrice } from '../../lib/format'
import { SideBadge, Stat } from './shared'

// ─── Detail modal ─────────────────────────────────────────────────────────────

export function DetailModal({ item, exchange, onClose }: {
  item: UserAsset | Position
  exchange: string
  onClose: () => void
}) {
  const isAsset = 'avg_buy_price' in item
  const symbol = item.symbol.toUpperCase()
  const tvSymbol = `${exchange.toUpperCase()}:${symbol}USDT`

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" onClick={onClose}>
      <div
        className="bg-slate-800 border border-slate-700 rounded-2xl w-full max-w-2xl shadow-2xl overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex items-center justify-between px-6 py-4 border-b border-slate-700">
          <div className="flex items-center gap-3">
            <span className="text-xl font-bold text-white">{symbol}</span>
            <span className="text-sm text-slate-400 capitalize">{exchange}</span>
            {!isAsset && <SideBadge side={(item as Position).side} />}
          </div>
          <div className="flex items-center gap-2">
            <a
              href={`https://www.tradingview.com/chart/?symbol=${tvSymbol}`}
              target="_blank"
              rel="noopener noreferrer"
              className="text-slate-400 hover:text-blue-400 transition-colors"
              title="Open in TradingView"
            >
              <ExternalLink size={16} />
            </a>
            <button onClick={onClose} className="text-slate-400 hover:text-white transition-colors">
              <X size={20} />
            </button>
          </div>
        </div>

        {/* Price chart */}
        <div className="bg-slate-900 px-2 py-2">
          <PriceChart symbol={symbol} height={240} />
        </div>

        {/* Stats */}
        <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 p-6">
          {isAsset ? (
            <>
              <Stat label="Quantity" value={`${(item as UserAsset).quantity}`} />
              <Stat label="Avg Buy Price" value={fmtUsdPrice((item as UserAsset).avg_buy_price)} />
              <Stat label="Current Price" value={fmtUsdPrice((item as UserAsset).current_price)} />
              <Stat
                label="Position Value"
                value={fmt$((item as UserAsset).quantity * (item as UserAsset).current_price)}
              />
              {(item as UserAsset).avg_buy_price > 0 && (
                <Stat
                  label="Unrealized PnL"
                  value={fmt$(
                    ((item as UserAsset).current_price - (item as UserAsset).avg_buy_price) *
                      (item as UserAsset).quantity,
                  )}
                  pnl
                />
              )}
            </>
          ) : (
            <>
              <Stat label="Size" value={`${(item as Position).quantity}`} />
              <Stat label="Entry Price" value={fmtUsdPrice((item as Position).entry_price)} />
              <Stat label="Mark Price" value={fmtUsdPrice((item as Position).mark_price)} />
              <Stat label="Unrealized PnL" value={fmt$((item as Position).pnl)} pnl />
              <Stat label="Leverage" value={(item as Position).leverage} />
              <Stat label="Margin" value={(item as Position).margin_mode} />
            </>
          )}
        </div>
      </div>
    </div>
  )
}
