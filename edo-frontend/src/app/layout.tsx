import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, NavLink, Navigate, Outlet, useLocation, useNavigate } from 'react-router'

import { api, query } from '@/api/client'
import type { Me, Notification } from '@/api/types'
import chevron from '@/assets/urban/chevron-down.svg'
import deco from '@/assets/urban/deco.svg'
import { Icon, NavIcon } from '@/components/icons'
import { usePopover } from '@/components/popover'
import { QueryState, formatDateTime } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { UserMenu } from '@/features/auth/dev-login'
import { LANGUAGES, setLanguage } from '@/i18n'

/** Pages behind sign-in: the header of the prototype (logo, search, notifications, language,
 *  person, sign-out; the sections below), and the page itself. */
export function AppLayout() {
  const { t } = useTranslation()
  const me = useMe()
  const location = useLocation()

  if (me.isLoading || me.error) return <QueryState loading={me.isLoading} error={me.error} onRetry={() => void me.refetch()} />
  if (!me.data) return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />

  const roles = [...new Set(me.data.roles.map((r) => r.role))]
  // The task card, drafts and periodic tasks belong to «Поручения».
  const inTasks = /^\/(tasks|drafts|series)(\/|$)/.test(location.pathname)

  return (
    <>
      <header className="app-header">
        <div className="htop">
          <Brand />
          <GlobalSearch />
          <div className="hright">
            <Bell me={me.data} roleNames={roles.map((r) => t(`role.${r}`)).join(', ')} />
            <LanguageMenu />
            <span className="hsep" aria-hidden="true" />
            <UserMenu me={me.data} roleNames={roles.map((r) => t(`role.${r}`)).join(', ')} />
            <SignOut />
          </div>
        </div>
        <nav className="main">
          <NavLink to="/" end className={navClass}>
            <NavIcon name="dashboard" />
            {t('nav.dashboard')}
          </NavLink>
          <NavLink to="/tasks" className={() => (inTasks ? 'on' : '')} aria-current={inTasks ? 'page' : undefined}>
            <NavIcon name="tasks" />
            {t('nav.tasks')}
          </NavLink>
          {hasRole(me.data, 'GIVER', 'HEAD') && (
            <NavLink to="/svod" className={navClass}>
              <NavIcon name="svod" />
              {t('nav.svod')}
            </NavLink>
          )}
          {hasRole(me.data, 'ADMIN') && (
            <NavLink to="/admin" className={navClass}>
              <NavIcon name="admin" />
              {t('admin.nav')}
            </NavLink>
          )}
        </nav>
      </header>
      <div className="shell">
        <img className="deco" src={deco} alt="" aria-hidden="true" width={616} height={488} />
        <main>
          <Outlet />
        </main>
      </div>
    </>
  )
}

// The prototype marks the current section with .on; NavLink's own "active" is not styled.
const navClass = ({ isActive }: { isActive: boolean }) => (isActive ? 'on' : '')

function Brand() {
  const { t, i18n } = useTranslation()
  const branding = useQuery({ queryKey: ['branding', i18n.language], queryFn: () => api.get<{ systemName: string; logoUrl?: string }>('/public/branding') })
  return (
    <Link className="brand" to="/">
      {branding.data?.logoUrl ? <img className="logo object-contain" src={branding.data.logoUrl} alt="" /> : <Logo />}
      <span className="brand-t">
        <b>{branding.data?.systemName ?? 'EDO'}</b>
        <small>{t('app.subtitle')}</small>
      </span>
    </Link>
  )
}

/** The mark of the prototype, used until an administrator uploads the organisation's logo. */
export function Logo() {
  return (
    <svg className="logo" viewBox="0 0 45.0732 44" fill="none" aria-hidden="true">
      <path d="M28.3317 0.912194H44.1073V43.2488H31.5512V12.1805H17.0634L28.3317 0.912194Z" fill="#214FBF" />
      <path d="M13.522 15.4H28.6537V43.2488H17.3854V27.1512H2.25366L13.522 15.4Z" fill="#214FBF" />
      <path d="M14.1659 30.3707H0.643902V43.2488H14.1659V30.3707Z" fill="#3C6FFF" />
    </svg>
  )
}

/** Search by number or text: Enter opens «Поручения» with that search; Ctrl+K focuses it. */
function GlobalSearch() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        input.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  return (
    <label className="gsearch">
      <Icon name="search" />
      <input
        ref={input}
        type="search"
        placeholder={t('app.searchPlaceholder')}
        aria-label={t('app.searchLabel')}
        autoComplete="off"
        onKeyDown={(e) => {
          if (e.key !== 'Enter') return
          const q = e.currentTarget.value.trim()
          e.currentTarget.blur()
          void navigate('/tasks' + query({ q: q || undefined }))
        }}
      />
      <kbd>Ctrl K</kbd>
    </label>
  )
}

/** The bell: unread count on a red badge; a click shows the latest unread notifications. */
function Bell({ me, roleNames }: { me: Me; roleNames: string }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const location = useLocation()
  const { open, setOpen, box } = usePopover()
  const unread = useQuery({
    queryKey: ['notifications', 'unread'],
    queryFn: () => api.get<{ count: number }>('/notifications/unread-count'),
    refetchInterval: 60_000,
  })
  const latest = useQuery({
    queryKey: ['notifications', 'list', true, 0, i18n.language, 5],
    queryFn: () => api.page<Notification>('/notifications/' + query({ unread: true, page: 0, size: 5 })),
    enabled: open,
  })
  const read = useMutation({
    mutationFn: (id: number) => api.post(`/notifications/${id}/read`),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['notifications'] }),
  })
  const count = unread.data?.count ?? 0
  return (
    <div className="hpop" ref={box}>
      <button
        type="button"
        className={'nt-bell' + (open || location.pathname === '/notifications' ? ' on' : '')}
        aria-label={t('ntf.title')}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M18 10a6 6 0 1 0-12 0v8h12v-8zm2 8.667l.4.533a.5.5 0 0 1-.4.8H4a.5.5 0 0 1-.4-.8l.4-.533V10a8 8 0 1 1 16 0v8.667zM9.5 21h5a2.5 2.5 0 1 1-5 0z" />
        </svg>
        {count > 0 && <span className="nt-badge">{count}</span>}
      </button>
      {open && (
        <div className="nt-pop" role="dialog" aria-label={t('ntf.title')}>
          <div className="nt-head">
            <b>{t('ntf.title')}</b>
            <span>
              {me.fullName} · {roleNames}
            </span>
          </div>
          <ul className="nt-list">
            {latest.isLoading && (
              <li className="nt-row">
                <p className="nt-hint m-0">{t('app.loading')}</p>
              </li>
            )}
            {latest.data?.items.length === 0 && (
              <li className="nt-row">
                <p className="nt-hint m-0">{t('ntf.noneNew')}</p>
              </li>
            )}
            {latest.data?.items.map((n) => (
              <li key={n.id} className="nt-row">
                <div className="nt-line">
                  <span className="nt-dot" />
                  <span className="nt-label">{n.text}</span>
                </div>
                <p className="nt-hint">
                  {formatDateTime(n.createdAt)}
                  {n.taskId && (
                    <>
                      {' · '}
                      <Link
                        to={`/tasks/${n.taskId}`}
                        onClick={() => {
                          read.mutate(n.id)
                          setOpen(false)
                        }}
                      >
                        {t('ntf.open')}
                      </Link>
                    </>
                  )}
                </p>
              </li>
            ))}
          </ul>
          <div className="nt-foot">
            <Link to="/notifications" onClick={() => setOpen(false)}>
              {t('ntf.all')}
            </Link>
          </div>
        </div>
      )}
    </div>
  )
}

const SHORT: Record<string, string> = { uz: 'Oʻzb', 'uz-Cyrl': 'Ўзб', ru: 'Рус' }

/** Language choice: the short name in the header, the full names in the menu. */
function LanguageMenu() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const { open, setOpen, box } = usePopover()
  const pick = (code: string) => {
    setOpen(false)
    if (code === i18n.language) return
    setLanguage(code)
    // Labels and messages come from the backend in the chosen language: fetch them again.
    void api.patch('/me', { locale: code }).catch(() => undefined)
    void qc.invalidateQueries()
  }
  return (
    <div className="hpop" ref={box}>
      <button type="button" className="lang" aria-label={t('app.language')} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span>{SHORT[i18n.language] ?? i18n.language}</span>
        <img src={chevron} alt="" width={20} height={20} />
      </button>
      {open && (
        <div className="lang-m" role="menu">
          {LANGUAGES.map((l) => (
            <MenuRadio key={l.code} checked={l.code === i18n.language} onClick={() => pick(l.code)}>
              {l.label}
            </MenuRadio>
          ))}
        </div>
      )}
    </div>
  )
}

function MenuRadio({ checked, onClick, children }: { checked: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" role="menuitemradio" aria-checked={checked} className="lang-i" onClick={onClick}>
      <span>{children}</span>
      <Icon name="check" className="lang-ok" />
    </button>
  )
}

function SignOut() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const signOut = useMutation({
    mutationFn: () => api.post('/auth/logout'),
    onSuccess: () => {
      qc.clear()
      qc.setQueryData(['me'], null)
    },
  })
  return (
    <button type="button" className="logout-btn" title={t('nav.logout')} aria-label={t('nav.logout')} onClick={() => signOut.mutate()} disabled={signOut.isPending}>
      <Icon name="logout" />
    </button>
  )
}
