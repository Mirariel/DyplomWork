import { describe, expect, it } from 'vitest'
import { defaultOrderValues, describeErrors, targetCredentialIds } from '../formState'
import { limitSchema, marketSchema } from '../schemas'

describe('targetCredentialIds', () => {
  const groups = [{ id: 2, member_ids: [7, 9] }, { id: 3, member_ids: [] }]
  it('resolves a single key and a group', () => {
    expect(targetCredentialIds('cred:5', groups)).toEqual([5])
    expect(targetCredentialIds('group:2', groups)).toEqual([7, 9])
  })
  it('returns null for empty, unknown or empty groups', () => {
    expect(targetCredentialIds('', groups)).toBeNull()
    expect(targetCredentialIds('group:99', groups)).toBeNull()
    expect(targetCredentialIds('group:3', groups)).toBeNull()
    expect(targetCredentialIds('cred:abc', groups)).toBeNull()
  })
})

describe('defaultOrderValues', () => {
  // Регресія: форма без цих значень ніколи не проходила валідацію схеми —
  // кнопка Place Order нічого не робила, навіть коли все заповнено на екрані.
  it('makes a filled limit order valid together with user input', () => {
    const values = { ...defaultOrderValues('limit', 'BTC-USDT-SWAP'), credential_id: 3, sz: 30, px: 57099 }
    expect(limitSchema.safeParse(values).success).toBe(true)
  })
  it('works for a market order and for spot', () => {
    const values = { ...defaultOrderValues('market', 'ETH-USDT'), category: 'spot', credential_id: 1, sz: 5 }
    expect(marketSchema.safeParse(values).success).toBe(true)
  })
  it('without defaults the same input is rejected (the old bug)', () => {
    expect(limitSchema.safeParse({ side: 'buy', sz: 30, px: 57099 }).success).toBe(false)
  })
})

describe('describeErrors', () => {
  it('flattens nested react-hook-form errors with readable labels', () => {
    const errors = {
      sz: { type: 'too_small', message: 'Size must be > 0' },
      lever: { type: 'invalid_type', message: 'Required' },
      tp: { tpTriggerPx: { type: 'invalid_type', message: 'Required' } },
    }
    expect(describeErrors(errors)).toEqual([
      'Size: Size must be > 0',
      'Leverage: Required',
      'tp.tpTriggerPx: Required',
    ])
  })
  it('returns an empty list for no errors', () => {
    expect(describeErrors({})).toEqual([])
  })
})
