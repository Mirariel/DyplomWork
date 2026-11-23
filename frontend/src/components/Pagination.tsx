import { useEffect, useState, type KeyboardEvent } from 'react'
import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight } from 'lucide-react'
import { parsePageInput } from '../lib/pagination'

interface PaginationProps {
  page: number // поточна сторінка, з 1
  totalPages: number
  total: number // загальна кількість записів
  onPageChange: (page: number) => void
  /** Підпис кількості записів, напр. "угод" → "(741 угод)". */
  unit?: string
  compact?: boolean
}

/**
 * Пагінація зі стрілками і полем номера сторінки: введіть номер і натисніть
 * Enter (або приберіть фокус) — таблиця перейде на цю сторінку.
 */
export default function Pagination({ page, totalPages, total, onPageChange, unit, compact }: PaginationProps) {
  const [draft, setDraft] = useState(String(page))

  // поле завжди показує актуальну сторінку після стрілок / зміни фільтрів
  useEffect(() => setDraft(String(page)), [page])

  if (totalPages <= 1) return null

  const go = (p: number) => {
    if (p !== page) onPageChange(p)
    setDraft(String(p))
  }

  const commit = () => {
    const p = parsePageInput(draft, totalPages)
    if (p === null) {
      setDraft(String(page))
      return
    }
    go(p)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      commit()
    } else if (e.key === 'Escape') {
      setDraft(String(page))
      e.currentTarget.blur()
    }
  }

  const icon = compact ? 14 : 16
  const btn = 'p-1.5 rounded bg-slate-700 hover:bg-slate-600 disabled:opacity-40 disabled:cursor-not-allowed text-slate-300'

  return (
    <div className={`flex items-center justify-between gap-3 px-4 border-t border-slate-700 ${compact ? 'py-2' : 'py-3'}`}>
      <div className="flex items-center gap-2 text-xs text-slate-400">
        <span>Сторінка</span>
        <input
          type="number"
          inputMode="numeric"
          min={1}
          max={totalPages}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={onKeyDown}
          onBlur={commit}
          onFocus={(e) => e.currentTarget.select()}
          aria-label="Номер сторінки"
          title="Введіть номер сторінки і натисніть Enter"
          className="w-14 px-1.5 py-0.5 rounded bg-slate-900 border border-slate-600 text-center text-slate-200
                     focus:outline-none focus:border-blue-500 [appearance:textfield]
                     [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
        />
        <span>
          з {totalPages}
          <span className="text-slate-500"> ({total}{unit ? ` ${unit}` : ''})</span>
        </span>
      </div>
      <div className="flex gap-2">
        <button type="button" disabled={page <= 1} onClick={() => go(1)} className={btn} aria-label="Перша сторінка" title="Перша сторінка">
          <ChevronsLeft size={icon} />
        </button>
        <button type="button" disabled={page <= 1} onClick={() => go(page - 1)} className={btn} aria-label="Попередня сторінка">
          <ChevronLeft size={icon} />
        </button>
        <button type="button" disabled={page >= totalPages} onClick={() => go(page + 1)} className={btn} aria-label="Наступна сторінка">
          <ChevronRight size={icon} />
        </button>
        <button type="button" disabled={page >= totalPages} onClick={() => go(totalPages)} className={btn} aria-label="Остання сторінка" title="Остання сторінка">
          <ChevronsRight size={icon} />
        </button>
      </div>
    </div>
  )
}
