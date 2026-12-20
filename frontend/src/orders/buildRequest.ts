import type { CreateSmartOrderPayload, PlaceOrderPayload } from '../api'
import type { AvailableOrderType } from './types'

/** Значення форми після перевірки схемою (поля залежать від типу ордера). */
export interface OrderFormValues {
  side: 'buy' | 'sell'
  category: 'spot' | 'futures'
  sz: number
  sizeMode?: 'abs' | 'pct'
  lever?: number
  tdMode?: 'cross' | 'isolated'
  reduceOnly?: boolean
  px?: number
  attachTpSl?: boolean
  tpPx?: number
  slPx?: number
  callbackRatio?: number
  triggerPx?: number
  triggerDirection?: 'up' | 'down'
}

export type OrderRequest =
  | { kind: 'order'; payload: PlaceOrderPayload }
  | { kind: 'smart'; payload: CreateSmartOrderPayload }

/** Типи, які чекають ціни на нашому сервері (smart_orders). */
export const SMART_TYPES: readonly AvailableOrderType[] = ['tpsl', 'trailing_stop', 'trigger']

/** «%» балансу сервер рахує лише в момент розміщення — умовним ордерам потрібна кількість. */
export const allowsPct = (type: AvailableOrderType) => !SMART_TYPES.includes(type)

/**
 * Напрямок тригера → тип на сервері. Для sell stop_loss спрацьовує на падінні,
 * take_profit — на зростанні; для buy навпаки.
 */
export function triggerKind(side: 'buy' | 'sell', direction: 'up' | 'down'): 'stop_loss' | 'take_profit' {
  return (side === 'sell') === (direction === 'down') ? 'stop_loss' : 'take_profit'
}

/** Тіло запиту для одного акаунту. Усе, що видно у формі, має потрапити сюди. */
export function buildOrderRequest(
  type: AvailableOrderType, values: OrderFormValues, credentialId: number, symbol: string,
): OrderRequest {
  const futures = values.category === 'futures'
  const common = {
    credential_id: credentialId,
    symbol,
    side: values.side,
    category: values.category,
    ...(futures ? { margin_mode: values.tdMode ?? 'cross' } : {}),
  }
  const leverage = futures && values.lever ? { leverage: `${values.lever}x` } : {}
  const reduceOnly = futures && values.reduceOnly ? { reduce_only: true } : {}

  if (type === 'limit' || type === 'market') {
    const attach = values.attachTpSl && !(futures && values.reduceOnly)
    return {
      kind: 'order',
      payload: {
        ...common, ...leverage, ...reduceOnly,
        type,
        ...(values.sizeMode === 'pct' ? { amount_pct: values.sz } : { quantity: values.sz }),
        ...(type === 'limit' ? { price: values.px } : {}),
        ...(attach && values.tpPx ? { take_profit: values.tpPx } : {}),
        ...(attach && values.slPx ? { stop_loss: values.slPx } : {}),
      },
    }
  }

  if (values.sizeMode === 'pct') throw new Error('Conditional orders need a size in coins')
  if (type === 'tpsl') {
    return {
      kind: 'smart',
      payload: {
        ...common, type: 'tp_sl', quantity: values.sz,
        ...(values.tpPx ? { take_profit: values.tpPx } : {}),
        ...(values.slPx ? { stop_loss: values.slPx } : {}),
      },
    }
  }
  const smart = { ...common, ...leverage, ...reduceOnly, quantity: values.sz }
  if (type === 'trailing_stop') {
    return { kind: 'smart', payload: { ...smart, type: 'trailing_stop', callback_rate: values.callbackRatio } }
  }
  return {
    kind: 'smart',
    payload: {
      ...smart,
      type: triggerKind(values.side, values.triggerDirection ?? 'down'),
      trigger_price: values.triggerPx,
    },
  }
}
