import {
  createContext,
  useContext,
  useState,
  useEffect,
  useCallback,
  type ReactNode,
} from 'react'
import { login as apiLogin, logout as apiLogout, me } from '../api'
import type { User } from '../api'

// ─── Context types ────────────────────────────────────────────────────────────

interface AuthContextValue {
  user: User | null
  loading: boolean
  login: (login: string, password: string) => Promise<void>
  logout: () => Promise<void>
  updateUser: (user: User) => void
}

const AuthContext = createContext<AuthContextValue | null>(null)

// Ключ, де токен лежав до переходу на httpOnly cookie: прибираємо залишки.
const LEGACY_TOKEN_KEY = 'tt_token'

// ─── Provider ─────────────────────────────────────────────────────────────────

// Сесія — httpOnly cookie, яку JavaScript не бачить. Чи залогінений
// користувач, дізнаємося лише з /auth/me: 200 — так, 401 — ні.
export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null)
  const [loading, setLoading] = useState(true)

  // При старті: чи є дійсна сесія. Прапорець cancelled — для подвійного
  // запуску ефекту в React StrictMode (dev), див. P-031.
  useEffect(() => {
    localStorage.removeItem(LEGACY_TOKEN_KEY)
    let cancelled = false
    me()
      .then((u) => { if (!cancelled) setUser(u) })
      .catch(() => { if (!cancelled) setUser(null) })
      .finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [])

  const login = useCallback(async (loginId: string, password: string) => {
    const data = await apiLogin(loginId, password)
    setUser(data.user)
  }, [])

  const logout = useCallback(async () => {
    try {
      await apiLogout() // сервер стирає cookie
    } catch {
      // ignore server errors on logout
    }
    setUser(null)
  }, [])

  const updateUser = useCallback((u: User) => {
    setUser(u)
  }, [])

  return (
    <AuthContext.Provider value={{ user, loading, login, logout, updateUser }}>
      {children}
    </AuthContext.Provider>
  )
}

// ─── Hook ─────────────────────────────────────────────────────────────────────

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within AuthProvider')
  return ctx
}
