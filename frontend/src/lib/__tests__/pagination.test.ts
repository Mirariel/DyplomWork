import { describe, expect, it } from 'vitest'
import { pageToOffset, parsePageInput } from '../pagination'

describe('parsePageInput', () => {
  it('accepts a page within range', () => {
    expect(parsePageInput('3', 10)).toBe(3)
    expect(parsePageInput(' 7 ', 10)).toBe(7)
  })

  it('clamps out-of-range pages to the first/last page', () => {
    expect(parsePageInput('0', 10)).toBe(1)
    expect(parsePageInput('-4', 10)).toBe(1)
    expect(parsePageInput('99', 10)).toBe(10)
  })

  it('truncates fractional input', () => {
    expect(parsePageInput('4.9', 10)).toBe(4)
  })

  it('rejects empty or non-numeric input', () => {
    expect(parsePageInput('', 10)).toBeNull()
    expect(parsePageInput('   ', 10)).toBeNull()
    expect(parsePageInput('abc', 10)).toBeNull()
    expect(parsePageInput('5', 0)).toBeNull()
  })
})

describe('pageToOffset', () => {
  it('converts 1-based page to offset', () => {
    expect(pageToOffset(1, 15)).toBe(0)
    expect(pageToOffset(4, 15)).toBe(45)
    expect(pageToOffset(0, 15)).toBe(0)
  })
})
