/**
 * Розбирає введений користувачем номер сторінки.
 * Повертає номер у межах [1, totalPages] або null, якщо ввід некоректний
 * (порожньо, не число) — тоді поле просто повертається до поточної сторінки.
 * Числа поза межами притискаються до першої/останньої сторінки.
 */
export function parsePageInput(raw: string, totalPages: number): number | null {
  const trimmed = raw.trim()
  if (trimmed === '' || totalPages < 1) return null
  const n = Number(trimmed)
  if (!Number.isFinite(n)) return null
  const page = Math.trunc(n)
  if (page < 1) return 1
  if (page > totalPages) return totalPages
  return page
}

/** Offset запиту для сторінки (сторінки рахуються з 1). */
export function pageToOffset(page: number, pageSize: number): number {
  return Math.max(0, (page - 1) * pageSize)
}
