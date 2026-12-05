import { useQuery } from '@tanstack/react-query'
import { getCredentials, type Credential } from '../api'

// Біржовий акаунт (api_credentials) — у схемі v4 боти, DCA та ордери
// прив'язані до конкретного ключа, а не до пари (user, exchange). Якщо на
// біржі кілька ключів, бекенд вимагає credential_id (422 без нього).

export function credentialLabel(c: Credential): string {
  const ex = c.exchange.toUpperCase()
  const name = c.label ? `${ex} · ${c.label}` : `${ex} (${c.api_key_hint})`
  return c.is_demo ? `${name} [DEMO]` : name
}

export function useActiveCredentials() {
  const { data = [], isLoading } = useQuery({
    queryKey: ['credentials'],
    queryFn: getCredentials,
    staleTime: 30_000,
  })
  return { creds: data.filter((c) => c.is_active), isLoading }
}

export function apiErrorMessage(e: unknown, fallback: string): string {
  const msg = (e as { response?: { data?: { error?: string } } })?.response?.data?.error
  return msg || fallback
}

interface Props {
  creds: Credential[]
  value: number | ''
  onChange: (id: number) => void
  className?: string
  name?: string
}

export default function AccountSelect({ creds, value, onChange, className, name }: Props) {
  return (
    <select
      name={name}
      value={value}
      onChange={(e) => onChange(Number(e.target.value))}
      className={className}
      required
    >
      {creds.map((c) => (
        <option key={c.id} value={c.id}>{credentialLabel(c)}</option>
      ))}
    </select>
  )
}
