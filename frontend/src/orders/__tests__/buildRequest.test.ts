import { describe, expect, it } from 'vitest'
import { buildOrderRequest, triggerKind, type OrderFormValues } from '../buildRequest'

const futures: OrderFormValues = { side: 'buy', category: 'futures', sz: 0.5, lever: 5, tdMode: 'isolated' }
const spot: OrderFormValues = { ...futures, category: 'spot' }
const build = (type: Parameters<typeof buildOrderRequest>[0], v: OrderFormValues) =>
  buildOrderRequest(type, v, 7, 'BTC-USDT-SWAP')

describe('buildOrderRequest: limit and market', () => {
  it('sends everything the form shows for a futures limit order', () => {
    expect(build('limit', { ...futures, px: 65000, attachTpSl: true, tpPx: 70000, slPx: 60000 })).toEqual({
      kind: 'order',
      payload: {
        credential_id: 7, symbol: 'BTC-USDT-SWAP', side: 'buy', category: 'futures', type: 'limit',
        quantity: 0.5, price: 65000, leverage: '5x', margin_mode: 'isolated', take_profit: 70000, stop_loss: 60000,
      },
    })
  })
  it('reduce only is sent and excludes attached TP/SL', () => {
    const { payload } = build('market', { ...futures, reduceOnly: true, attachTpSl: true, tpPx: 70000 })
    expect(payload).toMatchObject({ reduce_only: true, type: 'market' })
    expect(payload).not.toHaveProperty('take_profit')
    expect(payload).not.toHaveProperty('price')
  })
  it('percent goes to amount_pct, never to quantity', () => {
    const { payload } = build('market', { ...futures, sz: 10, sizeMode: 'pct' })
    expect(payload).toMatchObject({ amount_pct: 10 })
    expect(payload).not.toHaveProperty('quantity')
  })
  it('spot has no futures settings', () => {
    const { payload } = build('limit', { ...spot, px: 1, reduceOnly: true, attachTpSl: true, slPx: 0.9 })
    for (const k of ['leverage', 'margin_mode', 'reduce_only']) expect(payload).not.toHaveProperty(k)
    expect(payload).toMatchObject({ stop_loss: 0.9 })
  })
  it('turned-off TP/SL is not sent', () => {
    expect(build('limit', { ...futures, px: 1, attachTpSl: false, tpPx: 2 }).payload).not.toHaveProperty('take_profit')
  })
})

describe('buildOrderRequest: conditional orders', () => {
  it('tp/sl', () => {
    expect(build('tpsl', { ...futures, side: 'sell', tpPx: 70000, slPx: 60000 })).toEqual({
      kind: 'smart',
      payload: {
        credential_id: 7, symbol: 'BTC-USDT-SWAP', side: 'sell', category: 'futures', type: 'tp_sl',
        quantity: 0.5, take_profit: 70000, stop_loss: 60000, margin_mode: 'isolated',
      },
    })
  })
  it('trailing stop', () => {
    expect(build('trailing_stop', { ...futures, side: 'sell', callbackRatio: 1.5, reduceOnly: true }).payload)
      .toMatchObject({ type: 'trailing_stop', callback_rate: 1.5, reduce_only: true, quantity: 0.5 })
  })
  it('trigger direction picks the server type', () => {
    expect(triggerKind('sell', 'down')).toBe('stop_loss')
    expect(triggerKind('sell', 'up')).toBe('take_profit')
    expect(triggerKind('buy', 'up')).toBe('stop_loss')
    expect(triggerKind('buy', 'down')).toBe('take_profit')
    expect(build('trigger', { ...futures, triggerPx: 70000, triggerDirection: 'up' }).payload)
      .toMatchObject({ type: 'stop_loss', trigger_price: 70000, leverage: '5x' })
  })
  it('never sends a percent as coins', () => {
    for (const t of ['tpsl', 'trailing_stop', 'trigger'] as const) {
      expect(() => build(t, { ...futures, sz: 10, sizeMode: 'pct' })).toThrow()
    }
  })
})
