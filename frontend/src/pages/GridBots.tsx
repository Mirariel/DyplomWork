import { useState, type FormEvent } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { Play, Square, Trash2, ChevronDown, ChevronUp } from 'lucide-react'
import AccountSelect, { useActiveCredentials, apiErrorMessage } from '../components/AccountSelect'
import { createBot, listBots, getBot, startBot, stopBot, deleteBot, type CreateBotPayload, type Bot } from '../api'
import { fmt$, fmtUsdPrice } from '../lib/format'

// ─── Helpers ──────────────────────────────────────────────────────────────────

const STATUS_COLORS: Record<string, string> = {
  running: 'bg-green-900/50 text-green-400',
  stopped: 'bg-slate-700 text-slate-400',
  error: 'bg-red-900/50 text-red-400',
}

function StatusBadge({ status }: { status: string }) {
  return (
    <span
      className={`text-xs font-medium px-2 py-0.5 rounded-full capitalize ${
        STATUS_COLORS[status] ?? 'bg-slate-700 text-slate-400'
      }`}
    >
      {status}
    </span>
  )
}

function Spinner() {
  return (
    <div className="flex justify-center py-10">
      <div className="w-6 h-6 border-2 border-blue-500 border-t-transparent rounded-full animate-spin" />
    </div>
  )
}

// ─── Create form ──────────────────────────────────────────────────────────────

function CreateBotForm() {
  const qc = useQueryClient()
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const { creds, isLoading: credsLoading } = useActiveCredentials()
  const [credId, setCredId] = useState<number | ''>('')
  const activeCred = creds.find((c) => c.id === credId) ?? creds[0]
  const activeCredId = activeCred?.id ?? ''

  const mutation = useMutation({
    mutationFn: createBot,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['bots'] })
      setSuccess('Bot created successfully.')
      setError('')
      setTimeout(() => setSuccess(''), 3000)
    },
    onError: (e) => {
      setError(apiErrorMessage(e, 'Failed to create bot.'))
      setSuccess('')
    },
  })

  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    if (!activeCred) return
    const fd = new FormData(e.currentTarget)
    const payload: CreateBotPayload = {
      credential_id: activeCred.id,
      exchange: activeCred.exchange,
      symbol: (fd.get('symbol') as string).toUpperCase(),
      category: fd.get('category') as string,
      price_low: parseFloat(fd.get('price_low') as string),
      price_high: parseFloat(fd.get('price_high') as string),
      grids: parseInt(fd.get('grids') as string, 10),
      qty_per_grid: parseFloat(fd.get('qty_per_grid') as string),
    }
    mutation.mutate(payload)
  }

  if (!credsLoading && creds.length === 0) {
    return (
      <div className="bg-slate-800 rounded-xl border border-slate-700 p-5">
        <h2 className="font-semibold text-white mb-2">Create Grid Bot</h2>
        <p className="text-slate-400 text-sm">No exchange accounts yet. Add an API key in Portfolio → Credentials.</p>
      </div>
    )
  }

  return (
    <div className="bg-slate-800 rounded-xl border border-slate-700 p-5">
      <h2 className="font-semibold text-white mb-4">Create Grid Bot</h2>

      {error && (
        <div className="mb-3 px-3 py-2 rounded bg-red-900/40 border border-red-700 text-red-300 text-sm">
          {error}
        </div>
      )}
      {success && (
        <div className="mb-3 px-3 py-2 rounded bg-green-900/40 border border-green-700 text-green-300 text-sm">
          {success}
        </div>
      )}

      <form
        onSubmit={handleSubmit}
        className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3"
      >
        <div>
          <label className="label-sm">Account</label>
          <AccountSelect
            creds={creds}
            value={activeCredId}
            onChange={setCredId}
            className="input-field"
          />
        </div>

        <div>
          <label className="label-sm">Symbol</label>
          <input
            name="symbol"
            required
            placeholder="BTC"
            className="input-field uppercase"
          />
        </div>

        <div>
          <label className="label-sm">Category</label>
          <select name="category" className="input-field">
            <option value="spot">Spot</option>
            <option value="futures">Futures</option>
          </select>
        </div>

        <div>
          <label className="label-sm">Price Low ($)</label>
          <input
            name="price_low"
            type="number"
            step="any"
            min="0"
            required
            placeholder="55000"
            className="input-field"
          />
        </div>

        <div>
          <label className="label-sm">Price High ($)</label>
          <input
            name="price_high"
            type="number"
            step="any"
            min="0"
            required
            placeholder="75000"
            className="input-field"
          />
        </div>

        <div>
          <label className="label-sm">Grids (2–100)</label>
          <input
            name="grids"
            type="number"
            min="2"
            max="100"
            required
            defaultValue={10}
            className="input-field"
          />
        </div>

        <div>
          <label className="label-sm">Qty per Grid</label>
          <input
            name="qty_per_grid"
            type="number"
            step="any"
            min="0"
            required
            placeholder="0.001"
            className="input-field"
          />
        </div>

        <div className="flex items-end">
          <button
            type="submit"
            disabled={mutation.isPending}
            className="w-full px-4 py-2.5 bg-blue-600 hover:bg-blue-500 disabled:opacity-50 text-white text-sm font-medium rounded-lg transition-colors"
          >
            {mutation.isPending ? 'Creating…' : 'Create Bot'}
          </button>
        </div>
      </form>
    </div>
  )
}

// ─── Bot card (expandable) ────────────────────────────────────────────────────

function BotCard({ bot }: { bot: Bot }) {
  const qc = useQueryClient()
  const [expanded, setExpanded] = useState(false)

  const { data: botDetail } = useQuery({
    queryKey: ['bot', bot.id],
    queryFn: () => getBot(bot.id),
    enabled: expanded,
  })

  const startMutation = useMutation({
    mutationFn: startBot,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['bots'] }),
  })

  const stopMutation = useMutation({
    mutationFn: stopBot,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['bots'] }),
  })

  const deleteMutation = useMutation({
    mutationFn: deleteBot,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['bots'] }),
  })

  const isStopped = bot.status === 'stopped'
  const failed = [startMutation, stopMutation, deleteMutation].find((m) => m.isError)
  const actionError = failed && apiErrorMessage(failed.error, 'Action failed')
  // Поточна сітка: ордери, що висять на біржі або чекають повтору (без історії виконаних)
  const activeLevels = (botDetail?.grid_levels ?? []).filter(
    (gl) => gl.status === 'open' || gl.status === 'pending',
  ).sort((a, b) => b.level - a.level) // вгорі найвища ціна

  return (
    <div className="bg-slate-800 rounded-xl border border-slate-700 overflow-hidden">
      {/* Header row */}
      <div className="flex items-center gap-4 p-4">
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="font-semibold text-white">
              {bot.symbol}
            </span>
            <span className="text-xs text-slate-400 capitalize">({bot.exchange})</span>
            <StatusBadge status={bot.status} />
          </div>
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-400">
            <span>
              Range: {fmtUsdPrice(bot.price_low)} – {fmtUsdPrice(bot.price_high)}
            </span>
            <span>{bot.grids} grids</span>
            <span
              className={`font-medium ${
                bot.total_profit >= 0 ? 'text-green-400' : 'text-red-400'
              }`}
            >
              Profit: {bot.total_profit >= 0 ? '+' : ''}
              {fmt$(bot.total_profit)}
            </span>
          </div>
          {bot.error_message && (
            <p
              className={`mt-1 text-xs break-words ${
                bot.status === 'error' ? 'text-red-400' : 'text-amber-400'
              }`}
            >
              {bot.error_message}
            </p>
          )}
          {actionError && <p role="alert" className="mt-1 text-xs break-words text-red-400">{actionError}</p>}
        </div>

        {/* Actions */}
        <div className="flex items-center gap-2 flex-shrink-0">
          {!isStopped && (
            <button
              onClick={() => stopMutation.mutate(bot.id)}
              disabled={stopMutation.isPending}
              title="Stop"
              className="p-1.5 rounded-lg bg-slate-700 hover:bg-slate-600 text-slate-300 disabled:opacity-50 transition-colors"
            >
              <Square size={15} />
            </button>
          )}
          {bot.status !== 'running' && (
            <button
              onClick={() => startMutation.mutate(bot.id)}
              disabled={startMutation.isPending}
              title="Start"
              className="p-1.5 rounded-lg bg-green-800/60 hover:bg-green-700/60 text-green-400 disabled:opacity-50 transition-colors"
            >
              <Play size={15} />
            </button>
          )}
          <button
            onClick={() => deleteMutation.mutate(bot.id)}
            disabled={deleteMutation.isPending || !isStopped}
            title={isStopped ? 'Delete' : 'Stop bot first'}
            className="p-1.5 rounded-lg bg-slate-700 hover:bg-red-900/50 text-slate-400 hover:text-red-400 disabled:opacity-40 transition-colors"
          >
            <Trash2 size={15} />
          </button>
          <button
            onClick={() => setExpanded((v) => !v)}
            className="p-1.5 rounded-lg bg-slate-700 hover:bg-slate-600 text-slate-300 transition-colors"
            title={expanded ? 'Collapse' : 'Expand grid levels'}
          >
            {expanded ? <ChevronUp size={15} /> : <ChevronDown size={15} />}
          </button>
        </div>
      </div>

      {/* Grid levels */}
      {expanded && (
        <div className="border-t border-slate-700">
          {!botDetail ? (
            <div className="py-4">
              <Spinner />
            </div>
          ) : activeLevels.length === 0 ? (
            <p className="px-5 py-4 text-sm text-slate-500">No grid levels yet.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-xs">
                <thead>
                  <tr className="text-slate-400 border-b border-slate-700">
                    <th className="px-4 py-2 text-left font-medium">Level</th>
                    <th className="px-4 py-2 text-left font-medium">Price</th>
                    <th className="px-4 py-2 text-left font-medium">Side</th>
                    <th className="px-4 py-2 text-left font-medium">Bought at</th>
                    <th className="px-4 py-2 text-left font-medium">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {activeLevels.map((gl) => (
                    <tr
                      key={gl.id}
                      className="border-b border-slate-700/50 hover:bg-slate-700/30 transition-colors"
                    >
                      <td className="px-4 py-2 text-slate-500">#{gl.level}</td>
                      <td className="px-4 py-2 text-slate-300">{fmtUsdPrice(gl.price)}</td>
                      <td className="px-4 py-2">
                        <span
                          className={`px-1.5 py-0.5 rounded font-medium ${
                            gl.side === 'buy'
                              ? 'bg-green-900/40 text-green-400'
                              : 'bg-red-900/40 text-red-400'
                          }`}
                        >
                          {gl.side.toUpperCase()}
                        </span>
                      </td>
                      <td className="px-4 py-2 text-slate-400">
                        {gl.entry_price ? fmtUsdPrice(gl.entry_price) : '—'}
                      </td>
                      <td className="px-4 py-2 text-slate-400">
                        <span className="capitalize">{gl.status}</span>
                        {gl.status === 'pending' && gl.attempts > 0 && (
                          <span className="ml-1 text-amber-400" title={gl.last_error}>
                            (retry {gl.attempts})
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

// ─── Bots list ────────────────────────────────────────────────────────────────

function BotsList() {
  const { data: bots = [], isLoading } = useQuery({
    queryKey: ['bots'],
    queryFn: listBots,
    refetchInterval: 15_000,
  })

  if (isLoading) return <Spinner />

  if (bots.length === 0)
    return (
      <div className="bg-slate-800 rounded-xl border border-slate-700 px-5 py-8 text-center text-sm text-slate-500">
        No grid bots yet. Create one above.
      </div>
    )

  return (
    <div className="space-y-3">
      {bots.map((bot) => (
        <BotCard key={bot.id} bot={bot} />
      ))}
    </div>
  )
}

// ─── Page ─────────────────────────────────────────────────────────────────────

export default function GridBots() {
  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-white">Grid Bots</h1>
      <CreateBotForm />
      <BotsList />
    </div>
  )
}
