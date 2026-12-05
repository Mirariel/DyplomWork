import { useState, useRef, type FormEvent } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { Trash2, Plus, TrendingUp } from 'lucide-react'
import { getCredentials, addCredential, deleteCredential, fullSync, type AddCredentialPayload, type Credential } from '../../api'
import { fmtDate } from '../../lib/format'
import { KNOWN_EXCHANGES, Spinner } from './shared'

// ─── Credentials tab ──────────────────────────────────────────────────────────

export function CredentialsTab() {
  const qc = useQueryClient()
  const [showForm, setShowForm] = useState(false)
  const [formError, setFormError] = useState('')
  const formRef = useRef<HTMLFormElement>(null)

  const { data: creds = [], isLoading } = useQuery({ queryKey: ['credentials'], queryFn: getCredentials })

  const addMutation = useMutation({
    mutationFn: addCredential,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['credentials'] })
      setShowForm(false)
      formRef.current?.reset()
      setFormError('')
    },
    onError: () => setFormError('Failed to add credential.'),
  })

  const deleteMutation = useMutation({
    mutationFn: deleteCredential,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['credentials'] }),
  })

  const syncMutation = useMutation({
    mutationFn: fullSync,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['portfolio'] }),
  })

  const [exchange, setExchange] = useState('binance')
  const needsPassphrase = exchange === 'okx' || exchange === 'kucoin'
  // Demo Trading є лише в бірж з торгівлею через API
  const supportsDemo = exchange === 'binance' || exchange === 'okx' || exchange === 'bybit'

  const handleAdd = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const fd = new FormData(e.currentTarget)
    const payload: AddCredentialPayload = {
      exchange: fd.get('exchange') as string,
      label: fd.get('label') as string,
      api_key: fd.get('api_key') as string,
      api_secret: fd.get('api_secret') as string,
    }
    const passphrase = fd.get('passphrase') as string
    if (passphrase) payload.passphrase = passphrase
    if (supportsDemo && fd.get('is_demo') === 'on') payload.is_demo = true
    addMutation.mutate(payload)
  }

  if (isLoading) return <Spinner />

  return (
    <div className="space-y-4">
      {creds.length === 0 ? (
        <p className="text-slate-500 text-sm py-4">No API credentials added yet.</p>
      ) : (
        <div className="space-y-2">
          {creds.map((c: Credential) => (
            <div key={c.id} className="flex items-center justify-between p-4 bg-slate-700/50 rounded-lg border border-slate-700">
              <div>
                <p className="text-sm font-medium text-white capitalize">
                  {c.exchange}
                  {c.label && <span className="text-slate-400 font-normal"> — {c.label}</span>}
                  {c.is_demo && (
                    <span className="ml-2 align-middle text-[10px] font-semibold uppercase tracking-wide px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300" title="Demo Trading: віртуальний баланс біржі">
                      Demo
                    </span>
                  )}
                </p>
                <p className="text-xs text-slate-500 mt-0.5 font-mono">{c.api_key_hint || '••••••••'}</p>
                <p className="text-xs text-slate-600 mt-0.5">
                  Added {fmtDate(c.created_at)}
                  {c.last_sync_at && ` · Last sync ${fmtDate(c.last_sync_at)}`}
                </p>
                {c.last_sync_error && (
                  <p className="text-xs text-red-400 mt-0.5 truncate max-w-xs" title={c.last_sync_error}>
                    ⚠ {c.last_sync_error}
                  </p>
                )}
              </div>
              <button
                onClick={() => deleteMutation.mutate(c.id)}
                disabled={deleteMutation.isPending}
                className="text-slate-400 hover:text-red-400 transition-colors p-1.5"
              >
                <Trash2 size={16} />
              </button>
            </div>
          ))}
        </div>
      )}

      <div className="flex gap-2">
        {!showForm && (
          <button
            onClick={() => setShowForm(true)}
            className="flex items-center gap-2 px-4 py-2 bg-blue-600 hover:bg-blue-500 text-white text-sm font-medium rounded-lg transition-colors"
          >
            <Plus size={15} /> Add API Key
          </button>
        )}
        {creds.length > 0 && (
          <button
            onClick={() => syncMutation.mutate()}
            disabled={syncMutation.isPending}
            className="flex items-center gap-2 px-4 py-2 bg-slate-700 hover:bg-slate-600 disabled:opacity-50 text-slate-300 text-sm rounded-lg transition-colors"
          >
            {syncMutation.isPending ? (
              <div className="w-4 h-4 border-2 border-slate-400 border-t-transparent rounded-full animate-spin" />
            ) : (
              <TrendingUp size={15} />
            )}
            Sync Now
          </button>
        )}
      </div>

      {showForm && (
        <form ref={formRef} onSubmit={handleAdd}
          className="bg-slate-700/40 rounded-xl border border-slate-700 p-5 space-y-3">
          <h3 className="font-medium text-white text-sm">Add API Credential</h3>
          {formError && <p className="text-xs text-red-400 bg-red-900/30 px-3 py-2 rounded">{formError}</p>}
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="label-sm">Exchange</label>
              <select name="exchange" value={exchange} onChange={(e) => setExchange(e.target.value)} className="input-field">
                {KNOWN_EXCHANGES.map((ex) => (
                  <option key={ex} value={ex}>{ex.toUpperCase()}</option>
                ))}
              </select>
            </div>
            <div>
              <label className="label-sm">Label</label>
              <input name="label" required placeholder="My Binance Key" className="input-field" />
            </div>
            <div>
              <label className="label-sm">API Key</label>
              <input name="api_key" required placeholder="API Key" className="input-field" />
            </div>
            <div>
              <label className="label-sm">API Secret</label>
              <input name="api_secret" required type="password" placeholder="API Secret" className="input-field" />
            </div>
            {needsPassphrase && (
              <div>
                <label className="label-sm">Passphrase</label>
                <input name="passphrase" type="password" placeholder="Passphrase" className="input-field" />
              </div>
            )}
          </div>
          {supportsDemo && (
            <label className="flex items-start gap-2 text-sm text-slate-300 cursor-pointer">
              <input name="is_demo" type="checkbox" className="mt-0.5" />
              <span>
                Demo Trading key
                <span className="block text-xs text-slate-500">
                  Orders go to the exchange&apos;s demo server with a virtual balance. Create the key in the
                  exchange&apos;s demo mode — it does not work on the real server.
                </span>
              </span>
            </label>
          )}
          <div className="flex gap-2 pt-1">
            <button type="submit" disabled={addMutation.isPending}
              className="px-4 py-2 bg-blue-600 hover:bg-blue-500 disabled:opacity-50 text-white text-sm font-medium rounded-lg transition-colors">
              {addMutation.isPending ? 'Saving…' : 'Save'}
            </button>
            <button type="button" onClick={() => setShowForm(false)}
              className="px-4 py-2 bg-slate-700 hover:bg-slate-600 text-slate-300 text-sm rounded-lg transition-colors">
              Cancel
            </button>
          </div>
        </form>
      )}
    </div>
  )
}
