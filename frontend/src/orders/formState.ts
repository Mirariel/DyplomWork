import type { AvailableOrderType } from './types'

export interface CredentialGroupLike {
  id: number
  member_ids: number[]
}

/**
 * credential_id-и для обраного в селекті значення:
 * "cred:5" → [5], "group:2" → учасники групи, інакше null.
 */
export function targetCredentialIds(target: string, groups: CredentialGroupLike[]): number[] | null {
  if (target.startsWith('cred:')) {
    const id = parseInt(target.slice(5), 10)
    return Number.isFinite(id) && id > 0 ? [id] : null
  }
  if (target.startsWith('group:')) {
    const gid = parseInt(target.slice(6), 10)
    const g = groups.find((x) => x.id === gid)
    return g && g.member_ids.length > 0 ? g.member_ids : null
  }
  return null
}

/** Значення форми за замовчуванням — усі обов'язкові для схеми поля, яких немає на екрані до кліку. */
export function defaultOrderValues(orderType: AvailableOrderType, symbol: string) {
  return {
    sizeMode: 'abs' as const,
    triggerDirection: 'down' as const,
    // трейлінг — захист відкритої позиції, а не вхід у нову
    reduceOnly: orderType === 'trailing_stop',
    ordType: orderType,
    symbol,
    side: 'buy' as const,
    category: 'futures' as const,
    tdMode: 'cross' as const,
    lever: 10,
  }
}

/** Людські назви полів для повідомлення про невалідну форму. */
const FIELD_LABELS: Record<string, string> = {
  credential_id: 'API Key',
  symbol: 'Symbol',
  side: 'Side',
  category: 'Category',
  lever: 'Leverage',
  tdMode: 'Margin Mode',
  sz: 'Size',
  px: 'Price',
  ordType: 'Order type',
  tpPx: 'Take Profit',
  slPx: 'Stop Loss',
  callbackRatio: 'Callback Ratio',
  triggerPx: 'Trigger Price',
}

interface ErrorNode {
  message?: unknown
  [key: string]: unknown
}

/**
 * Плаский список помилок react-hook-form: "Size: Size must be > 0".
 * Потрібен, щоб форма не "мовчала", коли невалідне поле не має власного
 * місця для помилки на екрані.
 */
export function describeErrors(errors: Record<string, unknown>, prefix = ''): string[] {
  const out: string[] = []
  for (const [key, value] of Object.entries(errors)) {
    if (!value || typeof value !== 'object') continue
    const node = value as ErrorNode
    const path = prefix ? `${prefix}.${key}` : key
    if (typeof node.message === 'string' && node.message) {
      out.push(`${FIELD_LABELS[path] ?? path}: ${node.message}`)
    } else {
      out.push(...describeErrors(node as Record<string, unknown>, path))
    }
  }
  return out
}
