import { describe, expect, it } from 'vitest'
import { fmt$, fmtDateTime, fmtNum, fmtPct, fmtPercent, fmtPrice, fmtQty, fmtUsdPrice, priceDecimals, priceInput } from '../format'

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

  it('fmtPrice / fmtUsdPrice — дрібні ціни не стають 0.00', () => {
    expect(fmtPrice(0.000000005)).toBe('0.000000005')
    expect(fmtPrice(1.144e-8)).toBe('0.00000001144')
    expect(fmtPrice(0.00001234567)).toBe('0.00001235')
    expect(fmtUsdPrice(0.0000313)).toBe('$0.0000313')
    expect(fmtUsdPrice(668.64)).toBe('$668.64')
    expect(fmtUsdPrice(-0.0005)).toBe('-$0.0005')
    expect(fmtUsdPrice(0)).toBe('$0')
  })

  it('priceDecimals і priceInput — точність для поля вводу й ордера', () => {
    expect(priceDecimals(65000)).toBe(2)
    expect(priceDecimals(12.3)).toBe(4)
    expect(priceDecimals(0.5)).toBe(6)
    expect(priceDecimals(0.000000005)).toBe(12)
    expect(priceInput(65432.123)).toBe('65432.12')
    expect(priceInput(0.000000005)).toBe('0.000000005')
    expect(priceInput(1.5)).toBe('1.5')
    expect(priceInput(100)).toBe('100')
    expect(priceInput(0)).toBe('')
  })

  it('fmtQty — дрібні кількості не обрізаються', () => {
    expect(fmtQty(0.00000012)).toBe('0.00000012')
    expect(fmtQty(1234567.891)).toBe('1,234,567.89')
    expect(fmtQty(0.5)).toBe('0.5')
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
