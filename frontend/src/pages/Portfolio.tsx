import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { getPortfolio } from '../api'
import ExchangeSelector from '../components/ExchangeSelector'
import { fmt$ } from '../lib/format'
import { BalancesTab } from './portfolio/BalancesTab'
import { CredentialsTab } from './portfolio/CredentialsTab'
import { HistoryTab } from './portfolio/HistoryTab'
import { PositionsTab } from './portfolio/PositionsTab'
import { SpotTradesTab } from './portfolio/SpotTradesTab'

// ─── Portfolio page ────────────────────────────────────────────────────────────

const TABS = ['Balances', 'Positions', 'History', 'Spot Trades', 'Credentials'] as const
type Tab = (typeof TABS)[number]

export default function Portfolio() {
  const [tab, setTab] = useState<Tab>('Balances')
  const [selectedExchange, setSelectedExchange] = useState('')
  const { data } = useQuery({ queryKey: ['portfolio'], queryFn: getPortfolio })
  const totalValue = data?.total_value ?? 0

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between flex-wrap gap-3">
        <div>
          <h1 className="text-2xl font-bold text-white">Portfolio</h1>
          {totalValue > 0 && (
            <p className="text-slate-400 text-sm mt-0.5">
              Total value: <span className="text-white font-semibold">{fmt$(totalValue)}</span>
            </p>
          )}
        </div>
        {/* Account selector — один для всіх табів */}
        {tab !== 'Credentials' && (
          <ExchangeSelector value={selectedExchange} onChange={setSelectedExchange} />
        )}
      </div>

      {/* Tab bar */}
      <div className="flex gap-1 bg-slate-800/50 p-1 rounded-lg border border-slate-700 w-fit">
        {TABS.map((t) => (
          <button key={t} onClick={() => setTab(t)}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              tab === t ? 'bg-blue-600 text-white' : 'text-slate-400 hover:text-white'
            }`}>
            {t}
          </button>
        ))}
      </div>

      {/* Content */}
      <div className="bg-slate-800 rounded-xl border border-slate-700 overflow-hidden">
        {tab === 'Balances'    && <BalancesTab    selectedExchange={selectedExchange} />}
        {tab === 'Positions'   && <PositionsTab   selectedExchange={selectedExchange} />}
        {tab === 'History'     && <HistoryTab />}
        {tab === 'Spot Trades' && <SpotTradesTab  selectedExchange={selectedExchange} />}
        {tab === 'Credentials' && <div className="p-5"><CredentialsTab /></div>}
      </div>
    </div>
  )
}
