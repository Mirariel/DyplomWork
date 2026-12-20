import { useFormContext } from 'react-hook-form'
import { FieldWrap, Field, RadioGroup } from '../fields'
import { OrderOptions } from './OrderOptions'
import type { TriggerInput } from '../../schemas'

export function TriggerForm() {
  const { register, watch, setValue, formState: { errors } } = useFormContext<TriggerInput>()
  return (
    <>
      <FieldWrap label="When the price">
        <RadioGroup
          value={watch('triggerDirection') ?? 'down'}
          onChange={(v) => setValue('triggerDirection', v as 'up' | 'down', { shouldValidate: true })}
          options={[{ value: 'up', label: 'Rises to' }, { value: 'down', label: 'Falls to' }]}
        />
      </FieldWrap>
      <FieldWrap label="Trigger Price" error={errors.triggerPx}>
        <Field type="number" step="any" min="0" placeholder="65000" {...register('triggerPx', { valueAsNumber: true })} />
      </FieldWrap>
      <p className="col-span-full text-xs text-slate-400">Sends a market order when the last price reaches the trigger.</p>
      <OrderOptions />
    </>
  )
}
