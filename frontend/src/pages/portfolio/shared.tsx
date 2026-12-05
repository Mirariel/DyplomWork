// Спільні дрібні компоненти вкладок сторінки Portfolio.

import { useState } from 'react'
import { Check, X } from 'lucide-react'
import { isLong as isLongSide } from '../../lib/side'
import { fmt$, fmtPct, calcRoi } from '../../lib/format'

export const ALL = 'all'
export const KNOWN_EXCHANGES = ['binance', 'okx', 'bybit', 'kucoin', 'gate', 'kraken']

// ─── Shared UI ────────────────────────────────────────────────────────────────

export function Spinner() {
  return (
    <div className="flex justify-center py-10">
      <div className="w-6 h-6 border-2 border-blue-500 border-t-transparent rounded-full animate-spin" />
    </div>
  )
}

export function SideBadge({ side }: { side: string }) {
  return (
    <span className={`text-xs font-semibold px-2 py-0.5 rounded-full ${
      isLongSide(side) ? 'bg-green-900/50 text-green-400' : 'bg-red-900/50 text-red-400'
    }`}>
      {side.toUpperCase()}
    </span>
  )
}

export function PnlCell({ pnl, margin }: { pnl: number; margin: number }) {
  const roi = calcRoi(pnl, margin)
  const positive = pnl >= 0
  return (
    <div>
      <div className={`font-medium ${positive ? 'text-green-400' : 'text-red-400'}`}>
        {positive ? '+' : ''}{fmt$(pnl)}
      </div>
      {roi != null && (
        <div className={`text-[10px] ${positive ? 'text-green-500/70' : 'text-red-500/70'}`}>
          {fmtPct(roi)}
        </div>
      )}
    </div>
  )
}

// ─── Inline editable comment ──────────────────────────────────────────────────

export function EditableComment({ value, onSave }: { value: string; onSave: (v: string) => Promise<void> }) {
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(value)
  const [saving, setSaving] = useState(false)

  const save = async () => {
    setSaving(true)
    try { await onSave(text); setEditing(false) }
    finally { setSaving(false) }
  }

  if (!editing)
    return (
      <span className="text-slate-400 cursor-pointer hover:text-slate-200 text-xs italic" onClick={() => setEditing(true)}>
        {text || 'Add comment…'}
      </span>
    )

  return (
    <div className="flex items-center gap-1">
      <input
        autoFocus value={text} onChange={(e) => setText(e.target.value)}
        maxLength={150}
        className="bg-slate-700 border border-slate-600 rounded px-2 py-0.5 text-xs text-white focus:outline-none focus:border-blue-500 w-32"
        onKeyDown={(e) => { if (e.key === 'Enter') void save(); if (e.key === 'Escape') setEditing(false) }}
      />
      <button onClick={() => void save()} disabled={saving} className="text-green-400 hover:text-green-300 disabled:opacity-50"><Check size={13} /></button>
      <button onClick={() => setEditing(false)} className="text-slate-400 hover:text-slate-200"><X size={13} /></button>
    </div>
  )
}


export function Stat({ label, value, pnl = false }: { label: string; value: string; pnl?: boolean }) {
  const numVal = parseFloat(value.replace(/[$,+]/g, ''))
  const color = pnl ? (numVal >= 0 ? 'text-green-400' : 'text-red-400') : 'text-white'
  return (
    <div>
      <p className="text-xs text-slate-500 mb-0.5">{label}</p>
      <p className={`text-sm font-medium ${color}`}>{value}</p>
    </div>
  )
}
