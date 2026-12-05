// Axios-клієнт API: базовий шлях /api. JWT — у httpOnly cookie, яку браузер
// надсилає сам (withCredentials); JavaScript токена не бачить і не зберігає.

import axios from 'axios'

const api = axios.create({
  baseURL: '/api',
  withCredentials: true,
})

export default api
