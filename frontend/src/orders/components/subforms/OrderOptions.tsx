import { useFormContext } from 'react-hook-form'
import { Toggle } from '../fields'
import { ProtectionFields } from './ProtectionFields'

interface OptionValues {
  category?: 'spot' | 'futures'
  reduceOnly?: boolean
  attachTpSl?: boolean
}

/** Reduce Only (лише futures) і, для limit/market, прикріплені TP/SL. */
export function OrderOptions({ canAttach = false }: { canAttach?: boolean }) {
  const { watch, setValue } = useFormContext<OptionValues>()
  const isFutures = watch('category') === 'futures'
  const reduceOnly = isFutures && !!watch('reduceOnly')
  const attach = canAttach && !reduceOnly // закриття позиції захищати нічим
  const attached = attach && !!watch('attachTpSl')

  if (!isFutures && !attach) return null
  return (
    <>
      <div className="col-span-full flex gap-4 flex-wrap">
        {isFutures && (
          <Toggle
            checked={reduceOnly}
            onChange={(v) => setValue('reduceOnly', v, { shouldValidate: true })}
            label="Reduce Only"
            tooltip="Only closes an existing position, never opens a new one"
          />
        )}
        {attach && (
          <Toggle
            checked={attached}
            onChange={(v) => setValue('attachTpSl', v, { shouldValidate: true })}
            label="Attach TP/SL"
            tooltip="Take-profit and stop-loss start working when this order is filled"
          />
        )}
      </div>
      {attached && (
        <div className="col-span-full grid grid-cols-1 sm:grid-cols-2 gap-3 p-3 rounded-lg border border-slate-600 bg-slate-800/50">
          <p className="col-span-full text-xs text-slate-400">
            Starts when the order is filled and closes the filled amount at market price. One triggers, the other is cancelled.
          </p>
          <ProtectionFields />
        </div>
      )}
    </>
  )
}
