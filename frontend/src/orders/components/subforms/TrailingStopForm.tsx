import { useFormContext } from 'react-hook-form'
import { FieldWrap, Field } from '../fields'
import { OrderOptions } from './OrderOptions'
import type { TrailingStopInput } from '../../schemas'

export function TrailingStopForm() {
  const { register, formState: { errors } } = useFormContext<TrailingStopInput>()
  return (
    <>
      <FieldWrap
        label="Callback Ratio (%)"
        error={errors.callbackRatio}
        tooltip="Market order when the price pulls back this far from its best value since the order was created"
      >
        <Field type="number" step="0.01" min="0.01" max="50" placeholder="1.5" {...register('callbackRatio', { valueAsNumber: true })} />
      </FieldWrap>
      <OrderOptions />
    </>
  )
}
