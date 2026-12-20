import { ProtectionFields } from './ProtectionFields'

export function TpSlForm() {
  return (
    <>
      <div className="col-span-full text-xs text-blue-400 bg-blue-900/20 border border-blue-700/30 rounded-lg px-3 py-2">
        Closes an open position at market price. If TP triggers, SL is cancelled and vice versa.
      </div>
      <ProtectionFields />
    </>
  )
}
