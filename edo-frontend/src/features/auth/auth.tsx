import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useLocation, useSearchParams } from 'react-router'

import { ApiError, api } from '@/api/client'
import type { Me, Provider, Role } from '@/api/types'
import { Button, ErrorNote, Field, inputClass } from '@/components/ui'
import { LANGUAGES, setLanguage } from '@/i18n'

import { DevQuickLogin } from './dev-login'

/** The signed-in person, or null. A 401 is an answer here, not an error. */
export function useMe() {
  return useQuery({
    queryKey: ['me'],
    queryFn: async () => {
      try {
        return await api.get<Me>('/me')
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null
        throw e
      }
    },
    staleTime: 60_000,
    retry: false,
  })
}

export function hasRole(me: Me | null | undefined, ...roles: Role[]) {
  return !!me?.roles.some((r) => roles.includes(r.role))
}

export function LanguageSwitcher() {
  const { i18n } = useTranslation()
  const qc = useQueryClient()
  return (
    <select
      aria-label="Language"
      className="h-8 rounded-control border border-line bg-white px-2 text-sm"
      value={i18n.language}
      onChange={(e) => {
        setLanguage(e.target.value)
        // Labels and messages come from the backend in the chosen language: fetch them again.
        void api.patch('/me', { locale: e.target.value }).catch(() => undefined)
        void qc.invalidateQueries()
      }}
    >
      {LANGUAGES.map((l) => (
        <option key={l.code} value={l.code}>
          {l.label}
        </option>
      ))}
    </select>
  )
}

export function LoginPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const me = useMe()
  const location = useLocation()
  const [params] = useSearchParams()
  const from = (location.state as { from?: string } | null)?.from ?? '/'
  const [login, setLogin] = useState('')
  const [password, setPassword] = useState('')

  const branding = useQuery({ queryKey: ['branding', i18n.language], queryFn: () => api.get<{ systemName: string; logoUrl?: string }>('/public/branding') })
  const providers = useQuery({ queryKey: ['providers', i18n.language], queryFn: () => api.get<Provider[]>('/auth/providers') })
  const signIn = useMutation({
    mutationFn: () => api.post<Me>('/auth/login', { login, password }),
    onSuccess: (data) => qc.setQueryData(['me'], data),
  })

  if (me.data) return <Navigate to={from} replace />

  const ssoError = params.get('error')
  const local = providers.data?.some((p) => p.type === 'LOCAL')
  const outside = providers.data?.filter((p) => p.type !== 'LOCAL') ?? []

  const submit = (e: FormEvent) => {
    e.preventDefault()
    signIn.mutate()
  }

  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 p-4">
      <div className="w-full max-w-sm rounded-card bg-white p-6">
        <div className="mb-5 flex items-start justify-between gap-3">
          <div>
            {branding.data?.logoUrl && <img src={branding.data.logoUrl} alt="" className="mb-3 h-12 max-w-48 object-contain" />}
            <p className="text-lg font-semibold">{branding.data?.systemName ?? 'EDO'}</p>
            <p className="text-muted">{t('login.title')}</p>
          </div>
          <LanguageSwitcher />
        </div>

        {ssoError && (
          <p className="mb-3 rounded-control bg-bad-bg px-3 py-2 text-sm text-bad" role="alert">
            {t([`login.error.${ssoError}`, 'login.error.default'])}
          </p>
        )}

        {local && (
          <form onSubmit={submit} className="flex flex-col gap-3">
            <Field label={t('login.login')}>
              <input className={inputClass} value={login} onChange={(e) => setLogin(e.target.value)} autoComplete="username" autoFocus required />
            </Field>
            <Field label={t('login.password')}>
              <input className={inputClass} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
            </Field>
            <ErrorNote error={signIn.error} />
            <Button type="submit" variant="primary" disabled={signIn.isPending}>
              {t('login.submit')}
            </Button>
          </form>
        )}

        {local && outside.length > 0 && <p className="my-3 text-center text-muted">{t('login.or')}</p>}

        <div className="flex flex-col gap-2">
          {outside.map((p) => (
            // A page navigation, not a request: the browser goes to the provider and comes back signed in.
            <a
              key={p.code}
              href={`/api/v1/auth/login/${p.code}?returnTo=${encodeURIComponent(from)}`}
              className="flex h-8 items-center justify-center rounded-control border border-line hover:border-primary hover:text-primary"
            >
              {p.name}
            </a>
          ))}
        </div>
      </div>
      <DevQuickLogin />
    </div>
  )
}
