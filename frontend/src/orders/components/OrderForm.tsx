import { useEffect, useState } from 'react'
import { isAxiosError } from 'axios'
import { useForm, FormProvider } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getCredentials, listCredentialGroups, placeOrder, createSmartOrder } from '../../api'
import type { Credential } from '../../api'
import { OrderTypeSelector } from './OrderTypeSelector'
import { FieldWrap, Field, SelectField, RadioGroup } from './fields'
import { LimitForm } from './subforms/LimitForm'
import { MarketForm } from './subforms/MarketForm'
import { TpSlForm } from './subforms/TpSlForm'
import { TrailingStopForm } from './subforms/TrailingStopForm'
import { TriggerForm } from './subforms/TriggerForm'
import { limitSchema, marketSchema, tpslSchema, trailingStopSchema, triggerSchema } from '../schemas'
import type { AvailableOrderType } from '../types'
import { allowsPct, buildOrderRequest, type OrderFormValues, type OrderRequest } from '../buildRequest'
import { defaultOrderValues, describeErrors, targetCredentialIds } from '../formState'
import { z } from 'zod'

function credLabel(c: Credential) {
  return c.label || `${c.exchange.toUpperCase()} (${c.api_key_hint})`
}

const SCHEMA_MAP: Record<AvailableOrderType, z.ZodTypeAny> = {
  limit: limitSchema,
  market: marketSchema,
  tpsl: tpslSchema,
  trailing_stop: trailingStopSchema,
  trigger: triggerSchema,
}

// Біржі, де застосунок вміє ставити ордери (решта — лише читання)
const TRADING_EXCHANGES = ['binance', 'okx', 'bybit']

interface AccountResult {
  credentialId: number
  type: 'ok' | 'warn' | 'err'
  msg: string
}

function errorMessage(e: unknown): string {
  if (isAxiosError(e)) {
    const server = (e.response?.data as { error?: string } | undefined)?.error
    if (server) return server
    // Запит міг дійти: ордер може бути на біржі, навіть якщо відповіді немає
    if (!e.response) return 'No response. The order may have been placed, check the list above before trying again.'
  }
  return e instanceof Error ? e.message : 'Failed'
}

async function send(req: OrderRequest): Promise<Omit<AccountResult, 'credentialId'>> {
  if (req.kind === 'smart') {
    await createSmartOrder(req.payload)
    return { type: 'ok', msg: 'Conditional order created' }
  }
  const order = await placeOrder(req.payload)
  if (order.status === 'unknown') {
    return { type: 'warn', msg: 'The exchange did not confirm the order. It may be live: do not send it again, its status is being checked.' }
  }
  return { type: 'ok', msg: 'Order placed' }
}

const RESULT_STYLE = {
  ok: 'bg-green-900/40 border-green-700 text-green-300',
  warn: 'bg-amber-900/40 border-amber-700 text-amber-300',
  err: 'bg-red-900/40 border-red-700 text-red-300',
}

interface Props {
  symbol: string
  onSymbolChange?: (s: string) => void
}

export function OrderForm({ symbol, onSymbolChange: _onSymbolChange }: Props) {
  const qc = useQueryClient()
  const [orderType, setOrderType] = useState<AvailableOrderType>('limit')
  const [selectedTarget, setSelectedTarget] = useState('')
  const [formError, setFormError] = useState('')
  const [results, setResults] = useState<AccountResult[]>([]) // по одному на акаунт групи
  const [isPending, setIsPending] = useState(false)

  const { data: credentials = [] } = useQuery({ queryKey: ['credentials'], queryFn: getCredentials, staleTime: 30_000 })
  const { data: groups = [] } = useQuery({ queryKey: ['credential-groups'], queryFn: listCredentialGroups, staleTime: 30_000 })

  const activeCreds = credentials.filter((c) => c.is_active)

  const schema = SCHEMA_MAP[orderType]
  // defaultValues: схема вимагає ordType/side/category/tdMode/lever, а на екрані
  // вони з'являються лише після кліку — без них форма ніколи не була валідною.
  const methods = useForm({
    resolver: zodResolver(schema),
    mode: 'onChange',
    defaultValues: defaultOrderValues('limit', symbol) as Record<string, unknown>,
  })
  const { handleSubmit, register, watch, setValue, formState: { errors, isValid } } = methods

  // symbol і credential_id живуть поза полями форми (пропс / селект ключа),
  // але потрібні схемі — синхронізуємо їх у значення форми.
  useEffect(() => {
    setValue('symbol', symbol, { shouldValidate: true })
  }, [symbol, setValue])

  const selectTarget = (target: string) => {
    setSelectedTarget(target)
    setFormError('')
    setResults([])
    const ids = targetCredentialIds(target, groups)
    setValue('credential_id', ids ? ids[0] : undefined, { shouldValidate: true })
  }

  const category = watch('category') as 'spot' | 'futures' | undefined

  const sizeMode = (watch('sizeMode') as 'abs' | 'pct' | undefined) ?? 'abs'
  const coin = symbol.split('-')[0]

  const onSubmit = handleSubmit(async (data) => {
    setFormError('')
    setResults([])
    const credIDs = targetCredentialIds(selectedTarget, groups)
    if (!credIDs || credIDs.length === 0) {
      setFormError('Select an API key or group.')
      return
    }
    setIsPending(true)
    const settled = await Promise.allSettled(
      credIDs.map((id) => send(buildOrderRequest(orderType, data as unknown as OrderFormValues, id, symbol))),
    )
    setResults(settled.map((r, i) => ({
      credentialId: credIDs[i],
      ...(r.status === 'fulfilled' ? r.value : { type: 'err' as const, msg: errorMessage(r.reason) }),
    })))
    setIsPending(false)
    void qc.invalidateQueries({ queryKey: ['orders'] })
    void qc.invalidateQueries({ queryKey: ['smart-orders'] })
  }, (formErrors) => {
    // Невалідна форма більше не "мовчить": показуємо, що саме не так
    // (частина полів не має власного місця для помилки на екрані).
    const problems = describeErrors(formErrors as Record<string, unknown>)
    setResults([])
    setFormError(problems.length ? `Check: ${problems.join('; ')}` : 'Check the form fields.')
  })

  const toggleSizeMode = () => {
    // Розмір стираємо: інакше «10 %» мовчки стало б «10 BTC»
    setValue('sizeMode', sizeMode === 'abs' ? 'pct' : 'abs')
    setValue('sz', undefined, { shouldValidate: true })
  }

  const handleTypeChange = (t: AvailableOrderType) => {
    setOrderType(t)
    setResults([])
    setFormError('')
    // Скидаємо поля підформи, зберігаючи спільні (включно з size, symbol і ключем)
    const keep = ['side', 'category', 'lever', 'tdMode', 'sz', 'sizeMode', 'symbol', 'credential_id']
    const common = Object.fromEntries(keep.map((k) => [k, watch(k)]))
    if (sizeMode === 'pct' && !allowsPct(t)) {
      common.sizeMode = 'abs'
      // саме порожній рядок: undefined react-hook-form бере з поля на екрані, і «10 %» стало б «10 BTC»
      common.sz = ''
    }
    if (t === 'tpsl' || t === 'trailing_stop') common.side = 'sell' // захист лонгу; шорт — вибрати Buy
    methods.reset({ ...defaultOrderValues(t, symbol), ...common, ordType: t } as Record<string, unknown>)
  }

  const closes = orderType === 'tpsl' || orderType === 'trailing_stop'
  const credName = (id: number) => {
    const c = credentials.find((x) => x.id === id)
    return c ? credLabel(c) : `#${id}`
  }
  const isFutures = category === 'futures'

  return (
    <FormProvider {...methods}>
      <form onSubmit={onSubmit} className="bg-slate-800 rounded-xl border border-slate-700 p-5">
        <div className="flex items-center justify-between mb-4">
          <h2 className="font-semibold text-white">Place Order</h2>
          <OrderTypeSelector value={orderType} onChange={handleTypeChange} />
        </div>

        <div role="status" className="space-y-2">
          {formError && <div className={`px-3 py-2 rounded border text-sm ${RESULT_STYLE.err}`}>{formError}</div>}
          {results.map((r) => (
            <div key={r.credentialId} className={`px-3 py-2 rounded border text-sm ${RESULT_STYLE[r.type]}`}>
              <span className="font-medium">{credName(r.credentialId)}:</span> {r.msg}
            </div>
          ))}
          {(formError || results.length > 0) && <div className="h-1" />}
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
          {/* API Key / Group */}
          <FieldWrap label="API Key / Group">
            <SelectField value={selectedTarget} onChange={(e) => selectTarget(e.target.value)} required>
              <option value="">Select...</option>
              {activeCreds.length > 0 && (
                <optgroup label="API Keys">
                  {activeCreds.map((c) => (
                    <option key={c.id} value={`cred:${c.id}`} disabled={!TRADING_EXCHANGES.includes(c.exchange)}>
                      {credLabel(c)}{TRADING_EXCHANGES.includes(c.exchange) ? '' : ' (read-only)'}
                    </option>
                  ))}
                </optgroup>
              )}
              {groups.length > 0 && (
                <optgroup label="Groups">
                  {groups.map((g) => (
                    <option key={g.id} value={`group:${g.id}`}>{g.name} ({g.member_ids.length} keys)</option>
                  ))}
                </optgroup>
              )}
            </SelectField>
          </FieldWrap>

          {/* Side */}
          <FieldWrap label="Side">
            <div className="flex rounded-lg overflow-hidden border border-slate-600">
              {(['buy', 'sell'] as const).map((s) => (
                <button
                  key={s}
                  type="button"
                  onClick={() => setValue('side', s, { shouldValidate: true })}
                  className={`flex-1 py-2 text-sm font-medium transition-colors capitalize ${
                    watch('side') === s
                      ? s === 'buy' ? 'bg-green-600 text-white' : 'bg-red-600 text-white'
                      : 'bg-slate-700 text-slate-400 hover:bg-slate-600'
                  }`}
                >
                  {s}{closes ? (s === 'sell' ? ' (close long)' : ' (close short)') : ''}
                </button>
              ))}
            </div>
          </FieldWrap>

          {/* Category */}
          <FieldWrap label="Category">
            <RadioGroup
              value={(watch('category') as string | undefined) ?? 'futures'}
              onChange={(v) => setValue('category', v as 'spot' | 'futures', { shouldValidate: true })}
              options={[{ value: 'spot', label: 'Spot' }, { value: 'futures', label: 'Futures' }]}
            />
          </FieldWrap>

          {/* Leverage — futures only; TP/SL лише закриває позицію, плече їй не потрібне */}
          {isFutures && orderType !== 'tpsl' && (
            <FieldWrap label="Leverage" tooltip="Applied on the exchange before the order, to the whole position in this symbol" error={errors.lever as { message?: string } | undefined}>
              <Field
                type="number"
                min="1"
                max="125"
                placeholder="10"
                {...register('lever', { valueAsNumber: true })}
              />
            </FieldWrap>
          )}

          {isFutures && (
            <FieldWrap label="Margin Mode">
              <RadioGroup
                value={(watch('tdMode') as string | undefined) ?? 'cross'}
                onChange={(v) => setValue('tdMode', v as 'cross' | 'isolated')}
                options={[
                  { value: 'cross', label: 'Cross' },
                  { value: 'isolated', label: 'Isolated' },
                ]}
              />
            </FieldWrap>
          )}

          {/* Size — shared across all types */}
          <FieldWrap label={
            <span className="flex items-center gap-2">
              Size
              {allowsPct(orderType) && (
                <button
                  type="button"
                  onClick={toggleSizeMode}
                  title="Switch between coins and % of the account value"
                  className="text-xs px-1.5 py-0.5 rounded bg-slate-600 text-blue-400 hover:bg-slate-500"
                >
                  {sizeMode === 'abs' ? coin : '%'}
                </button>
              )}
            </span>
          } error={errors.sz as { message?: string } | undefined}>
            <div className="relative">
              <Field
                type="number"
                step="any"
                min={sizeMode === 'pct' ? '0.1' : '0'}
                max={sizeMode === 'pct' ? '100' : undefined}
                placeholder={sizeMode === 'abs' ? '0.01' : '10'}
                {...register('sz', { valueAsNumber: true })}
                className="pr-14"
              />
              <span className="absolute right-3 top-1/2 -translate-y-1/2 text-xs text-slate-500 pointer-events-none">
                {sizeMode === 'abs' ? coin : '%'}
              </span>
            </div>
          </FieldWrap>

          {/* Type-specific sub-form */}
          {orderType === 'limit' && <LimitForm />}
          {orderType === 'market' && <MarketForm />}
          {orderType === 'tpsl' && <TpSlForm />}
          {orderType === 'trailing_stop' && <TrailingStopForm />}
          {orderType === 'trigger' && <TriggerForm />}

          {/* Submit */}
          <div className="col-span-full pt-1 flex items-center gap-3">
            <button
              type="submit"
              disabled={isPending || !selectedTarget}
              title={!isValid ? 'Fill in all required fields' : undefined}
              className="px-6 py-2 bg-blue-600 hover:bg-blue-500 disabled:opacity-50 text-white text-sm font-medium rounded-lg transition-colors"
            >
              {isPending ? 'Placing...' : allowsPct(orderType) ? 'Place Order' : 'Create Order'}
            </button>
            {!isValid && <span className="text-xs text-slate-500">Fill all required fields</span>}
          </div>
        </div>
      </form>
    </FormProvider>
  )
}
