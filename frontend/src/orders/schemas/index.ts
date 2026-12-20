import { z } from 'zod'

const side = z.enum(['buy', 'sell'])
const marginMode = z.enum(['cross', 'isolated'])
const distribution = z.enum(['flat', 'ascending', 'descending'])

const baseFields = {
  side,
  symbol: z.string().min(1, 'Symbol required'),
  credential_id: z.number().int().positive('Select an API key'),
  category: z.enum(['spot', 'futures']),
}

const futuresFields = {
  tdMode: marginMode,
  lever: z.number().int().min(1).max(125),
}

/** Порожнє числове поле — це NaN (valueAsNumber), а не помилка. */
const optionalPrice = z.preprocess(
  (v) => (typeof v === 'number' && Number.isNaN(v) ? undefined : v),
  z.number().positive('Price must be > 0').optional(),
)

const size = {
  sz: z.number().positive('Size must be > 0'),
  sizeMode: z.enum(['abs', 'pct']).optional(),
}

const protection = { tpPx: optionalPrice, slPx: optionalPrice }

interface ProtectionValues { tpPx?: number; slPx?: number }

/** TP і SL на правильних боках. side — сторона ордера, що ЗАКРИВАЄ позицію. */
function checkProtection(v: ProtectionValues, side: 'buy' | 'sell', entry: number | undefined, ctx: z.RefinementCtx) {
  const issue = (path: string, message: string) => ctx.addIssue({ code: z.ZodIssueCode.custom, path: [path], message })
  if (v.tpPx === undefined && v.slPx === undefined) {
    issue('tpPx', 'Set TP or SL')
    return
  }
  const dir = side === 'sell' ? 1 : -1 // long: TP вище, SL нижче
  const word = (up: boolean) => (up ? 'above' : 'below')
  if (v.tpPx !== undefined && v.slPx !== undefined && (v.tpPx - v.slPx) * dir <= 0) {
    issue('tpPx', `TP must be ${word(dir > 0)} SL`)
    return
  }
  if (entry === undefined || !(entry > 0)) return
  if (v.tpPx !== undefined && (v.tpPx - entry) * dir <= 0) issue('tpPx', `TP must be ${word(dir > 0)} the price`)
  if (v.slPx !== undefined && (v.slPx - entry) * dir >= 0) issue('slPx', `SL must be ${word(dir < 0)} the price`)
}

interface RegularValues extends ProtectionValues {
  side: 'buy' | 'sell'
  category: string
  sz: number
  sizeMode?: 'abs' | 'pct'
  reduceOnly?: boolean
  attachTpSl?: boolean
  px?: number
}

function checkRegular(v: RegularValues, ctx: z.RefinementCtx) {
  if (v.sizeMode === 'pct' && v.sz > 100) {
    ctx.addIssue({ code: z.ZodIssueCode.custom, path: ['sz'], message: 'Max 100%' })
  }
  if (v.attachTpSl && !(v.category === 'futures' && v.reduceOnly)) {
    checkProtection(v, v.side === 'buy' ? 'sell' : 'buy', v.px, ctx)
  }
}

export const limitSchema = z.object({
  ordType: z.literal('limit'),
  ...baseFields,
  ...futuresFields,
  ...size,
  ...protection,
  px: z.number().positive('Price must be > 0'),
  reduceOnly: z.boolean().optional(),
  attachTpSl: z.boolean().optional(),
}).superRefine(checkRegular)

export const marketSchema = z.object({
  ordType: z.literal('market'),
  ...baseFields,
  ...futuresFields,
  ...size,
  ...protection,
  reduceOnly: z.boolean().optional(),
  attachTpSl: z.boolean().optional(),
}).superRefine(checkRegular)

export const tpslSchema = z.object({
  ordType: z.literal('tpsl'),
  ...baseFields,
  tdMode: marginMode.optional(),
  ...size,
  ...protection,
}).superRefine((v, ctx) => checkProtection(v, v.side, undefined, ctx))

export const chaseSchema = z.object({
  ordType: z.literal('chase'),
  ...baseFields,
  ...futuresFields,
  sz: z.number().positive('Size must be > 0'),
  chaseType: z.enum(['current', 'distance']),
  chaseVal: z.number().optional(),
  maxChaseType: z.enum(['distance', 'ratio']),
  maxChaseVal: z.number().positive('Max chase value must be > 0'),
  reduceOnly: z.boolean().optional(),
}).refine(
  (data) => data.chaseType !== 'distance' || (data.chaseVal !== undefined && data.chaseVal > 0),
  { message: 'Chase value required when type is distance', path: ['chaseVal'] },
)

export const advancedLimitSchema = z.object({
  ordType: z.literal('advanced_limit'),
  ...baseFields,
  ...futuresFields,
  execMode: z.enum(['post_only', 'fok', 'ioc']),
  px: z.number().positive('Price must be > 0'),
  sz: z.number().positive('Size must be > 0'),
  reduceOnly: z.boolean().optional(),
})

export const trailingStopSchema = z.object({
  ordType: z.literal('trailing_stop'),
  ...baseFields,
  ...futuresFields,
  ...size,
  callbackRatio: z.number({ invalid_type_error: 'Callback required' }).min(0.01, 'Min 0.01%').max(50, 'Max 50%'),
  reduceOnly: z.boolean().optional(),
})

export const triggerSchema = z.object({
  ordType: z.literal('trigger'),
  ...baseFields,
  ...futuresFields,
  ...size,
  triggerPx: z.number().positive('Trigger price must be > 0'),
  triggerDirection: z.enum(['up', 'down']),
  reduceOnly: z.boolean().optional(),
})

export const scaledSchema = z.object({
  ordType: z.literal('scaled'),
  ...baseFields,
  ...futuresFields,
  priceLow: z.number().positive('Low price must be > 0'),
  priceHigh: z.number().positive('High price must be > 0'),
  subOrderCount: z.number().int().min(2).max(100),
  totalSz: z.number().positive('Total size must be > 0'),
  distribution,
  reduceOnly: z.boolean().optional(),
}).refine(
  (data) => data.priceLow < data.priceHigh,
  { message: 'Low price must be less than high price', path: ['priceHigh'] },
)

export const anyOrderSchema = z.union([
  limitSchema,
  marketSchema,
  tpslSchema,
  chaseSchema,
  advancedLimitSchema,
  trailingStopSchema,
  triggerSchema,
  scaledSchema,
])

export type LimitInput = z.infer<typeof limitSchema>
export type MarketInput = z.infer<typeof marketSchema>
export type TpSlInput = z.infer<typeof tpslSchema>
export type ChaseInput = z.infer<typeof chaseSchema>
export type AdvancedLimitInput = z.infer<typeof advancedLimitSchema>
export type TrailingStopInput = z.infer<typeof trailingStopSchema>
export type TriggerInput = z.infer<typeof triggerSchema>
export type ScaledInput = z.infer<typeof scaledSchema>
export type AnyOrderInput = z.infer<typeof anyOrderSchema>
