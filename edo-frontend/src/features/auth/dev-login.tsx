// Development sign-in: sign in as any person, or switch to another one from the header,
// without a password. It shows only when the backend has it turned on (auth.dev-login);
// otherwise /auth/dev/users answers 404 and nothing here is drawn.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import { ApiError, api } from '@/api/client'
import type { Me, Role } from '@/api/types'
import { Icon } from '@/components/icons'
import { usePopover } from '@/components/popover'
import { ErrorNote } from '@/components/ui'

type DevUser = { login: string; fullName: string; roles: Role[]; position?: string }

const ROLE_ORDER: Role[] = ['GIVER', 'HEAD', 'EXECUTOR', 'ADMIN']

/** Two letters for the round avatar: the first letters of the first two words of the name. */
export function initials(name: string) {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0])
    .join('')
    .toUpperCase()
}

/** The people offered for development sign-in, or null when it is off. */
function useDevUsers() {
  const { i18n } = useTranslation()
  return useQuery({
    queryKey: ['dev-users', i18n.language],
    queryFn: async () => {
      try {
        return await api.get<DevUser[]>('/auth/dev/users')
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null
        throw e
      }
    },
    staleTime: 300_000,
    retry: false,
  })
}

function useDevSignIn() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  return useMutation({
    mutationFn: (login: string) => api.post<Me>('/auth/dev/login', { login }),
    onSuccess: (me) => {
      // Everything cached belongs to the previous person.
      qc.clear()
      qc.setQueryData(['me'], me)
      void navigate('/')
    },
  })
}

/** People grouped by role; someone with two roles appears in both groups. */
function RoleGroups({ users, current, onPick, busy }: { users: DevUser[]; current?: string; onPick: (login: string) => void; busy: boolean }) {
  const { t } = useTranslation()
  return (
    <>
      {ROLE_ORDER.map((role) => {
        const people = users.filter((u) => u.roles.includes(role))
        if (people.length === 0) return null
        return (
          <div key={role}>
            <p className="dg">{t(`role.${role}`)}</p>
            {people.map((u) => {
              const on = u.login === current
              return (
                <button key={u.login} type="button" className={clsx('du', on && 'on')} disabled={busy || on} onClick={() => onPick(u.login)}>
                  <span className="du-av">{initials(u.fullName)}</span>
                  <span className="du-t">
                    <b>{u.fullName}</b>
                    <small>{u.position ?? u.login}</small>
                  </span>
                  {on && (
                    <svg className="du-ck" viewBox="0 0 24 24" aria-hidden="true">
                      <path d="m5 12.5 4.5 4.5L19 7.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" />
                    </svg>
                  )}
                </button>
              )
            })}
          </div>
        )
      })}
    </>
  )
}

/** On the sign-in page: one click signs in as any demo person. */
export function DevQuickLogin() {
  const { t } = useTranslation()
  const users = useDevUsers()
  const signIn = useDevSignIn()
  if (!users.data?.length) return null
  return (
    <section className="card devcard">
      <p className="font-semibold">{t('dev.title')}</p>
      <p className="devnote">{t('dev.note')}</p>
      <RoleGroups users={users.data} onPick={(login) => signIn.mutate(login)} busy={signIn.isPending} />
      <ErrorNote error={signIn.error} />
    </section>
  )
}

/** The person in the header: name, roles and avatar. It opens a menu with the profile and,
 *  when development sign-in is on, switching to another person. */
export function UserMenu({ me, roleNames }: { me: Me; roleNames: string }) {
  const { t } = useTranslation()
  const users = useDevUsers()
  const signIn = useDevSignIn()
  const { open, setOpen, box } = usePopover()

  return (
    <div className="hpop" ref={box}>
      <button type="button" className={clsx('who', open && 'on')} aria-haspopup="menu" aria-expanded={open} aria-label={t('app.userMenu')} onClick={() => setOpen(!open)}>
        <span className="who-t">
          <p>{me.fullName}</p>
          {roleNames !== me.fullName && <p>{roleNames}</p>}
        </span>
        <span className="av" aria-hidden="true">
          {initials(me.fullName)}
        </span>
        <span className="chev" aria-hidden="true" />
      </button>
      {open && (
        <div className="umenu" role="menu">
          <Link to="/profile" className="du" role="menuitem" onClick={() => setOpen(false)}>
            <span className="du-av">
              <Icon name="profile" />
            </span>
            <span className="du-t">
              <b>{t('nav.profile')}</b>
              <small>{me.login}</small>
            </span>
          </Link>
          {!!users.data?.length && (
            <>
              <p className="dg">{t('dev.switch')}</p>
              <p className="devnote px-2.5">{t('dev.note')}</p>
              <RoleGroups users={users.data} current={me.login} onPick={(login) => signIn.mutate(login, { onSuccess: () => setOpen(false) })} busy={signIn.isPending} />
              <ErrorNote error={signIn.error} />
            </>
          )}
        </div>
      )}
    </div>
  )
}
