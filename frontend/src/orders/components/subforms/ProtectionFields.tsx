import { useFormContext } from 'react-hook-form'
import { FieldWrap, Field } from '../fields'

/** Ціни TP і SL; обидва виконуються market-ордером. */
export function ProtectionFields() {
  const { register, formState: { errors } } = useFormContext<{ tpPx?: number; slPx?: number }>()
  return (
    <>
      <FieldWrap label="Take Profit Price" error={errors.tpPx}>
        <Field type="number" step="any" min="0" placeholder="Optional" {...register('tpPx', { valueAsNumber: true })} />
      </FieldWrap>
      <FieldWrap label="Stop Loss Price" error={errors.slPx}>
        <Field type="number" step="any" min="0" placeholder="Optional" {...register('slPx', { valueAsNumber: true })} />
      </FieldWrap>
    </>
  )
}
