import { describe, it, expect } from 'vitest'
import {
  limitSchema, marketSchema, tpslSchema, chaseSchema,
  advancedLimitSchema, trailingStopSchema, triggerSchema, scaledSchema,
} from '../schemas'

const base = {
  symbol: 'BTC-USDT-SWAP',
  credential_id: 1,
  category: 'futures' as const,
  side: 'buy' as const,
  tdMode: 'cross' as const,
  lever: 10,
}

describe('limitSchema', () => {
  it('valid', () => {
    expect(limitSchema.safeParse({ ordType: 'limit', ...base, px: 65000, sz: 0.01 }).success).toBe(true)
  })
  it('size mode, percent limit and attached TP/SL', () => {
    const v = { ordType: 'limit', ...base, px: 65000, sz: 10 }
    const ok = (extra: object) => limitSchema.safeParse({ ...v, ...extra }).success
    expect(ok({ sizeMode: 'pct' })).toBe(true)
    expect(ok({ sizeMode: 'pct', sz: 101 })).toBe(false)
    expect(ok({ attachTpSl: true, tpPx: 70000, slPx: 60000 })).toBe(true)
    expect(ok({ attachTpSl: true, tpPx: 70000, slPx: NaN })).toBe(true) // порожнє поле
    expect(ok({ attachTpSl: true, tpPx: NaN, slPx: NaN })).toBe(false) // нічого не задано
    expect(ok({ attachTpSl: true, tpPx: 60000, slPx: 70000 })).toBe(false) // переплутані
    expect(ok({ attachTpSl: true, slPx: 66000 })).toBe(false) // SL лонгу вище за вхід
    expect(ok({ side: 'sell', attachTpSl: true, tpPx: 60000, slPx: 70000 })).toBe(true) // шорт
    expect(ok({ attachTpSl: false, tpPx: 1 })).toBe(true) // вимкнено — не перевіряємо
  })
  it('rejects px=0', () => {
    expect(limitSchema.safeParse({ ordType: 'limit', ...base, px: 0, sz: 0.01 }).success).toBe(false)
  })
})

describe('marketSchema', () => {
  it('valid', () => {
    expect(marketSchema.safeParse({ ordType: 'market', ...base, sz: 0.01 }).success).toBe(true)
  })
  it('rejects sz<=0', () => {
    expect(marketSchema.safeParse({ ordType: 'market', ...base, sz: -1 }).success).toBe(false)
  })
})

describe('tpslSchema', () => {
  it('valid TP only', () => {
    expect(tpslSchema.safeParse({
      ordType: 'tpsl', ...base, side: 'sell', sz: 0.01, tpPx: 70000, slPx: NaN,
    }).success).toBe(true)
  })
  it('rejects swapped TP and SL', () => {
    const v = { ordType: 'tpsl', ...base, side: 'sell', sz: 0.01, tpPx: 60000, slPx: 70000 }
    expect(tpslSchema.safeParse(v).success).toBe(false)
    expect(tpslSchema.safeParse({ ...v, side: 'buy' }).success).toBe(true)
  })
  it('rejects empty TP and SL', () => {
    expect(tpslSchema.safeParse({ ordType: 'tpsl', ...base, sz: 0.01 }).success).toBe(false)
  })
})

describe('chaseSchema', () => {
  it('valid current type', () => {
    expect(chaseSchema.safeParse({
      ordType: 'chase', ...base, sz: 0.01,
      chaseType: 'current', maxChaseType: 'distance', maxChaseVal: 100,
    }).success).toBe(true)
  })
  it('rejects distance without chaseVal', () => {
    expect(chaseSchema.safeParse({
      ordType: 'chase', ...base, sz: 0.01,
      chaseType: 'distance', maxChaseType: 'distance', maxChaseVal: 100,
    }).success).toBe(false)
  })
})

describe('advancedLimitSchema', () => {
  it('valid post_only', () => {
    expect(advancedLimitSchema.safeParse({
      ordType: 'advanced_limit', ...base, execMode: 'post_only', px: 65000, sz: 0.01,
    }).success).toBe(true)
  })
})

describe('trailingStopSchema', () => {
  it('valid ratio mode', () => {
    expect(trailingStopSchema.safeParse({
      ordType: 'trailing_stop', ...base, sz: 0.01, callbackRatio: 1.5,
    }).success).toBe(true)
  })
  it('rejects missing callback value', () => {
    expect(trailingStopSchema.safeParse({
      ordType: 'trailing_stop', ...base, sz: 0.01, callbackRatio: NaN,
    }).success).toBe(false)
  })
})

describe('triggerSchema', () => {
  it('valid', () => {
    expect(triggerSchema.safeParse({
      ordType: 'trigger', ...base, sz: 0.01, triggerPx: 65000, triggerDirection: 'up',
    }).success).toBe(true)
  })
})

describe('scaledSchema', () => {
  it('valid flat distribution', () => {
    expect(scaledSchema.safeParse({
      ordType: 'scaled', ...base, priceLow: 60000, priceHigh: 70000,
      subOrderCount: 5, totalSz: 0.05, distribution: 'flat',
    }).success).toBe(true)
  })
  it('rejects priceLow >= priceHigh', () => {
    expect(scaledSchema.safeParse({
      ordType: 'scaled', ...base, priceLow: 70000, priceHigh: 60000,
      subOrderCount: 5, totalSz: 0.05, distribution: 'flat',
    }).success).toBe(false)
  })
  it('rejects subOrderCount < 2', () => {
    expect(scaledSchema.safeParse({
      ordType: 'scaled', ...base, priceLow: 60000, priceHigh: 70000,
      subOrderCount: 1, totalSz: 0.05, distribution: 'flat',
    }).success).toBe(false)
  })
})
