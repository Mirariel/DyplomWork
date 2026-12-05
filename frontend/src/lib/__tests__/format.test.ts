import { describe, expect, it } from 'vitest'
import { fmt$, fmtDateTime, fmtNum, fmtPct, fmtPercent, fmtPrice } from '../format'

describe('format', () => {
  it('fmt$ — долари з двома знаками', () => {
    expect(fmt$(1234.5)).toBe('$1,234.50')
    expect(fmt$(0)).toBe('$0.00')
  })

  it('fmtPct зі знаком, fmtPercent без', () => {
    expect(fmtPct(12.345)).toBe('+12.35%')
    expect(fmtPct(-5)).toBe('-5.00%')
    expect(fmtPercent(56.25)).toBe('56.25%')
  })

  it('fmtNum — фіксована кількість знаків', () => {
    expect(fmtNum(1234.5)).toBe('1,234.50')
    expect(fmtNum(0.123456, 4)).toBe('0.1235')
  })

  it('fmtPrice — точність залежить від величини, зайві нулі прибрано', () => {
    expect(fmtPrice(0)).toBe('0')
    expect(fmtPrice(65432.1)).toBe('65,432.10')
    expect(fmtPrice(12.5)).toBe('12.50')
    expect(fmtPrice(12.3456)).toBe('12.3456')
    expect(fmtPrice(0.000123)).toBe('0.000123')
  })

  it('fmtDateTime — ISO і мілісекунди, порожня дата → тире', () => {
    const ms = new Date(2026, 11, 5, 14, 30).getTime()
    expect(fmtDateTime(ms)).toBe(fmtDateTime(new Date(ms).toISOString()))
    expect(fmtDateTime(ms)).toMatch(/Dec 5/)
    expect(fmtDateTime('')).toBe('—')
    expect(fmtDateTime(0)).toBe('—')
    expect(fmtDateTime(null)).toBe('—')
    expect(fmtDateTime('0001-01-01T00:00:00Z')).toBe('—')
  })
})
