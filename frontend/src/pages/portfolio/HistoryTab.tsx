import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { getHistory, updateHistoryComment, getSummary, type HistoryEntry } from '../../api'
import StatsPanel from '../../components/StatsPanel'
import Pagination from '../../components/Pagination'
import { pageToOffset } from '../../lib/pagination'
import { fmt$, fmtDate, fmtUsdPrice, parseLeverage, calcRR } from '../../lib/format'
import { useAppliedFilter } from '../../lib/useAppliedFilter'
import { Spinner, SideBadge, PnlCell, EditableComment } from './shared'

// ─── History tab ──────────────────────────────────────────────────────────────

export function HistoryTab() {
  const qc = useQueryClient()
  const [offset, setOffset] = useState(0)
  const { draft, applied, draftChanged, applyPreset, applyFilters: rawApply, clearFilters: rawClear, setFrom, setTo } = useAppliedFilter()
  const LIMIT = 15

  const applyFilters = () => { rawApply(); setOffset(0) }
  const clearFilters = () => { rawClear(); setOffset(0) }

  const { data, isLoading } = useQuery({
    queryKey: ['history', LIMIT, offset, applied.from, applied.to],
    queryFn: () => getHistory(LIMIT, offset, applied.from || undefined, applied.to || undefined),
  })

  const commentMutation = useMutation({
    mutationFn: ({ id, comment }: { id: number; comment: string }) => updateHistoryComment(id, comment),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['history'] }),
  })

  // analytics panel — same date range as table
  const { data: summary } = useQuery({
    queryKey: ['analytics-summary', applied.from, applied.to],
    queryFn: () => getSummary(0, '', applied.from || undefined, applied.to || undefined),
    staleTime: 60_000,
  })

  const entries: HistoryEntry[] = data?.data ?? []
  const total = data?.total ?? 0
  const totalPages = Math.ceil(total / LIMIT)
  const page = Math.floor(offset / LIMIT) + 1

  if (isLoading) return <Spinner />

  // Per-row computed values
  const rowData = entries.map((e) => {
    const lev = parseLeverage(e.leverage)
    const levLabel = lev > 0
      ? e.leverage
      : e.margin_mode === 'cross' ? 'Cross' : (e.margin_mode || '—')
    const marginModeLabel = e.margin_mode === 'isolated' ? 'Isolated' : 'Cross'
    return { levLabel, marginModeLabel }
  })

  const aggRR = summary ? calcRR(summary) : null

  return (
    <div className="flex gap-0">
      {/* Main table */}
      <div className="flex-1 min-w-0">

        {/* Period filter */}
        <div className="flex items-center gap-2 px-4 py-3 border-b border-slate-700 flex-wrap">
          {[{ label: '1d', days: 1 }, { label: '7d', days: 7 }, { label: '1m', days: 30 }, { label: '3m', days: 90 }].map((p) => (
            <button
              key={p.label}
              onClick={() => { applyPreset(p.label, p.days); setOffset(0) }}
              className={`px-2.5 py-1 text-xs font-medium rounded-lg transition-colors ${
                draft.preset === p.label
                  ? 'bg-blue-600 text-white'
                  : 'bg-slate-700 text-slate-400 hover:bg-slate-600 hover:text-white'
              }`}
            >
              {p.label}
            </button>
          ))}
          <span className="text-slate-700 text-xs">|</span>
          <input
            type="date"
            value={draft.from}
            onChange={(e) => setFrom(e.target.value)}
            className="text-xs bg-slate-700 border border-slate-600 text-slate-300 rounded-lg px-2 py-1.5 focus:outline-none focus:border-blue-500"
          />
          <span className="text-slate-600 text-xs">—</span>
          <input
            type="date"
            value={draft.to}
            onChange={(e) => setTo(e.target.value)}
            className="text-xs bg-slate-700 border border-slate-600 text-slate-300 rounded-lg px-2 py-1.5 focus:outline-none focus:border-blue-500"
          />
          <button onClick={applyFilters} disabled={!draftChanged}
            className="px-3 py-1 text-xs font-semibold rounded-lg bg-blue-600 text-white hover:bg-blue-500 disabled:opacity-40 disabled:cursor-not-allowed transition-colors">
            GO
          </button>
          {(applied.from || applied.to) && (
            <button onClick={clearFilters}
              className="text-xs text-slate-500 hover:text-slate-300 p-1 rounded bg-slate-700"
            >
              <X size={11} />
            </button>
          )}
          <span className="ml-auto text-xs text-slate-500">{total} угод</span>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-xs text-slate-400 border-b border-slate-700">
                {['Символ / Плече', 'Біржа', 'Side', 'Size', 'Тип маржі', 'Вхід', 'Вихід', 'PnL', 'Закрито', 'Коментар'].map((h) => (
                  <th key={h} className="px-4 py-3 text-left font-medium whitespace-nowrap">{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {entries.length === 0 ? (
                <tr>
                  <td colSpan={10} className="px-4 py-6 text-slate-500 text-center text-sm">
                    Немає закритих угод. Запустіть Sync History для імпорту.
                  </td>
                </tr>
              ) : entries.map((e, i) => {
                const { levLabel, marginModeLabel } = rowData[i]
                return (
                  <tr key={e.id} className="border-b border-slate-700/50 hover:bg-slate-700/40 transition-colors">
                    <td className="px-4 py-3">
                      <div className="font-medium text-white">{e.symbol}</div>
                      <div className="text-xs text-slate-500 mt-0.5">{levLabel}</div>
                    </td>
                    <td className="px-4 py-3 text-slate-300 capitalize">{e.exchange}</td>
                    <td className="px-4 py-3"><SideBadge side={e.side} /></td>
                    <td className="px-4 py-3">
                      <div className="text-slate-200">{e.max_size > 0 ? fmt$(e.max_size) : <span className="text-slate-600">—</span>}</div>
                      {e.margin > 0 && <div className="text-xs text-slate-500 mt-0.5">{fmt$(e.margin)}</div>}
                    </td>
                    <td className="px-4 py-3 text-slate-300">{marginModeLabel}</td>
                    <td className="px-4 py-3 text-slate-300">{fmtUsdPrice(e.entry_price)}</td>
                    <td className="px-4 py-3 text-slate-300">{fmtUsdPrice(e.exit_price)}</td>
                    <td className="px-4 py-3"><PnlCell pnl={e.realized_pnl} margin={e.margin} /></td>
                    <td className="px-4 py-3 text-slate-300 whitespace-nowrap">{fmtDate(e.closed_at)}</td>
                    <td className="px-4 py-3">
                      <EditableComment
                        value={e.comment ?? ''}
                        onSave={(comment) =>
                          commentMutation.mutateAsync({ id: e.id, comment }).then(() => undefined)
                        }
                      />
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>

        <Pagination page={page} totalPages={totalPages} total={total} unit="угод"
          onPageChange={(p) => setOffset(pageToOffset(p, LIMIT))} />
      </div>

      {/* Analytics sidebar */}
      <div className="w-56 flex-shrink-0 border-l border-slate-700 p-4">
        {summary ? (
          <StatsPanel
            summary={summary}
            aggRR={aggRR}
            title={applied.from || applied.to ? 'Статистика за період' : 'Загальна статистика'}
          />
        ) : (
          <div className="text-xs text-slate-600">Завантаження…</div>
        )}
      </div>
    </div>
  )
}
