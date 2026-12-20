import { useFormContext } from 'react-hook-form'
import { FieldWrap, Field } from '../fields'
import { OrderOptions } from './OrderOptions'
import type { LimitInput } from '../../schemas'

export function LimitForm() {
  const { register, formState: { errors } } = useFormContext<LimitInput>()
  return (
    <>
      <FieldWrap label="Price" error={errors.px}>
        <Field type="number" step="any" min="0" placeholder="65000" {...register('px', { valueAsNumber: true })} />
      </FieldWrap>
      <OrderOptions canAttach />
    </>
  )
}
