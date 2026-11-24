import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useTranslation } from 'react-i18next'
import { NavLink, Navigate, Outlet, useLocation } from 'react-router'

import { api } from '@/api/client'
import { Button, QueryState } from '@/components/ui'
import { LanguageSwitcher, hasRole, useMe } from '@/features/auth/auth'

/** Pages behind sign-in: header, navigation for the person's roles, and the page itself. */
export function AppLayout() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const me = useMe()
  const location = useLocation()

  const branding = useQuery({ queryKey: ['branding', i18n.language], queryFn: () => api.get<{ systemName: string; logoUrl?: string }>('/public/branding') })
  const unread = useQuery({
    queryKey: ['notifications', 'unread'],
    queryFn: () => api.get<{ count: number }>('/notifications/unread-count'),
    enabled: !!me.data,
    refetchInterval: 60_000,
  })
  const signOut = useMutation({
    mutationFn: () => api.post('/auth/logout'),
    onSuccess: () => {
      qc.clear()
      qc.setQueryData(['me'], null)
    },
  })

  if (me.isLoading || me.error) return <QueryState loading={me.isLoading} error={me.error} onRetry={() => void me.refetch()} />
  if (!me.data) return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />

  const link = ({ isActive }: { isActive: boolean }) =>
    clsx('rounded-full px-4 py-1.5 text-sm font-medium', isActive ? 'bg-primary text-white' : 'text-nav hover:bg-chip')
  const roles = [...new Set(me.data.roles.map((r) => r.role))]

  return (
    <div className="flex min-h-full flex-col">
      <header className="flex flex-wrap items-center gap-x-6 gap-y-2 bg-white px-4 py-3 md:px-6">
        <div className="flex items-center gap-3">
          {branding.data?.logoUrl ? (
            <img src={branding.data.logoUrl} alt="" className="h-9 max-w-32 object-contain" />
          ) : (
            <span className="flex h-9 w-9 items-center justify-center rounded-control bg-primary text-xs font-bold text-white">EDO</span>
          )}
          <span className="font-semibold">{branding.data?.systemName ?? 'EDO'}</span>
        </div>
        <nav className="flex flex-wrap items-center gap-1">
          <NavLink to="/" end className={link}>
            {t('nav.dashboard')}
          </NavLink>
          <NavLink to="/tasks" className={link}>
            {t('nav.tasks')}
          </NavLink>
          {hasRole(me.data, 'GIVER') && (
            <NavLink to="/new" className={link}>
              {t('nav.newTask')}
            </NavLink>
          )}
          {hasRole(me.data, 'GIVER') && (
            <NavLink to="/series" className={link}>
              {t('nav.series')}
            </NavLink>
          )}
          {hasRole(me.data, 'GIVER', 'HEAD') && (
            <NavLink to="/svod" className={link}>
              {t('nav.svod')}
            </NavLink>
          )}
          {hasRole(me.data, 'ADMIN') && (
            <NavLink to="/admin" className={link}>
              {t('admin.nav')}
            </NavLink>
          )}
          <NavLink to="/notifications" className={link}>
            {t('nav.notifications')}
            {!!unread.data?.count && <span className="ml-1.5 rounded-full bg-bad px-1.5 text-xs text-white">{unread.data.count}</span>}
          </NavLink>
        </nav>
        <div className="ml-auto flex flex-wrap items-center gap-3">
          {/* The name opens the person's own profile (language, Telegram). */}
          <NavLink to="/profile" className="rounded-control px-2 py-1 text-right leading-tight hover:bg-chip" title={t('nav.profile')}>
            <p className="font-medium">{me.data.fullName}</p>
            {/* The bootstrap administrator is named after the role: say it once. */}
            {roles.map((r) => t(`role.${r}`)).join(', ') !== me.data.fullName && (
              <p className="text-xs text-muted">{roles.map((r) => t(`role.${r}`)).join(', ')}</p>
            )}
          </NavLink>
          <LanguageSwitcher />
          <Button onClick={() => signOut.mutate()} disabled={signOut.isPending}>
            {t('nav.logout')}
          </Button>
        </div>
      </header>
      <main className="mx-auto w-full max-w-[1400px] flex-1 p-4 md:p-6">
        <Outlet />
      </main>
    </div>
  )
}
