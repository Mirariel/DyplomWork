// Ручна синхронізація з біржами.

import api from './client'

export const fullSync = () =>
  api.post('/sync/full').then((r) => r.data)

export const syncPositions = () =>
  api.post('/sync/positions').then((r) => r.data)

export const syncHistory = (days = 30) =>
  api.post('/sync/history', null, { params: { days } }).then((r) => r.data)

export const updatePrices = () =>
  api.get('/sync/prices').then((r) => r.data)
