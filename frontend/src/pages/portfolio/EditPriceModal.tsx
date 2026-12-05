import { useState } from 'react'
import { updateAssetPrice, type UserAsset } from '../../api'

// ─── Edit avg_buy_price modal ─────────────────────────────────────────────────

export function EditPriceModal({
  asset,
  onClose,
  onSaved,
}: {
  asset: UserAsset
  onClose: () => void
  onSaved: () => void
}) {
  const [price, setPrice] = useState(asset.avg_buy_price > 0 ? String(asset.avg_buy_price) : '')
  const [saving, setSaving] = useState(false)
  const [err, setErr] = useState('')

  const save = async () => {
    const v = parseFloat(price)
    setSaving(true)
    setErr('')
    try {
      await updateAssetPrice(asset.id, isNaN(v) ? 0 : v, !isNaN(v) && v > 0)
      onSaved()
      onClose()
    } catch {
      setErr('Failed to save price')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" onClick={onClose}>
      <div
        className="bg-slate-800 border border-slate-700 rounded-xl w-full max-w-sm p-6 shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h3 className="text-white font-semibold mb-1">Edit Entry Price</h3>
        <p className="text-slate-400 text-sm mb-4">{asset.symbol} · {asset.exchange}</p>

        {err && <p className="text-red-400 text-xs mb-3">{err}</p>}

        <label className="text-xs text-slate-400 mb-1 block">Average Buy Price (USD)</label>
        <input
          autoFocus
          type="number"
          step="any"
          value={price}
          onChange={(e) => setPrice(e.target.value)}
          placeholder="0.00"
          className="w-full bg-slate-700 border border-slate-600 rounded-lg px-3 py-2 text-white text-sm focus:outline-none focus:border-blue-500 mb-4"
          onKeyDown={(e) => { if (e.key === 'Enter') void save() }}
        />
        <p className="text-xs text-slate-500 mb-4">Leave empty to reset (auto-calculate from trades)</p>

        <div className="flex gap-2">
          <button
            onClick={() => void save()} disabled={saving}
            className="flex-1 py-2 bg-blue-600 hover:bg-blue-500 disabled:opacity-50 text-white text-sm font-medium rounded-lg transition-colors"
          >
            {saving ? 'Saving…' : 'Save'}
          </button>
          <button onClick={onClose} className="flex-1 py-2 bg-slate-700 hover:bg-slate-600 text-slate-300 text-sm rounded-lg transition-colors">
            Cancel
          </button>
        </div>
      </div>
    </div>
  )
}
