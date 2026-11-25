// Development sign-in: sign in as any person, or switch to another one from the header,
// without a password. It shows only when the backend has it turned on (auth.dev-login);
// otherwise /auth/dev/users answers 404 and nothing here is drawn.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { NavLink, useNavigate } from 'react-router'

import { ApiError, api } from '@/api/client'
import type { Me, Role } from '@/api/types'
import { ErrorNote } from '@/components/ui'

type DevUser = { login: string; fullName: string; roles: Role[]; position?: string }

const ROLE_ORDER: Role[] = ['GIVER', 'HEAD', 'EXECUTOR', 'ADMIN']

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
    <div className="flex flex-col gap-3">
      {ROLE_ORDER.map((role) => {
        const people = users.filter((u) => u.roles.includes(role))
        if (people.length === 0) return null
        return (
          <div key={role}>
            <p className="mb-1 text-xs font-semibold tracking-wide text-muted uppercase">{t(`role.${role}`)}</p>
            <ul className="flex flex-col">
              {people.map((u) => (
                <li key={u.login}>
                  <button
                    type="button"
                    disabled={busy || u.login === current}
                    onClick={() => onPick(u.login)}
                    className={clsx(
                      'flex w-full items-baseline justify-between gap-3 rounded-control px-2 py-1 text-left text-sm hover:bg-chip disabled:cursor-default',
                      u.login === current && 'bg-chip font-medium text-accent',
                    )}
                  >
                    <span>{u.fullName}</span>
                    <span className="truncate text-xs text-muted">{u.position ?? u.login}</span>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )
      })}
    </div>
  )
}

/** On the sign-in page: one click signs in as any demo person. */
export function DevQuickLogin() {
  const { t } = useTranslation()
  const users = useDevUsers()
  const signIn = useDevSignIn()
  if (!users.data?.length) return null
  return (
    <div className="w-full max-w-sm rounded-card border border-dashed border-warn bg-white p-4">
      <p className="font-semibold">{t('dev.title')}</p>
      <p className="mb-3 text-xs text-warn">{t('dev.note')}</p>
      <RoleGroups users={users.data} onPick={(login) => signIn.mutate(login)} busy={signIn.isPending} />
      <div className="mt-2 empty:hidden">
        <ErrorNote error={signIn.error} />
      </div>
    </div>
  )
}

/** The person's name in the header. With development sign-in on, it opens a menu to switch
 *  to another person; otherwise it is the link to the profile, as always. */
export function UserMenu({ me, roleNames }: { me: Me; roleNames: string }) {
  const { t } = useTranslation()
  const users = useDevUsers()
  const signIn = useDevSignIn()
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false)
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('mousedown', close)
      document.removeEventListener('keydown', esc)
    }
  }, [open])

  const name = (
    <>
      <p className="font-medium">{me.fullName}</p>
      {roleNames !== me.fullName && <p className="text-xs text-muted">{roleNames}</p>}
    </>
  )
  const nameClass = 'rounded-control px-2 py-1 text-right leading-tight hover:bg-chip'

  if (!users.data?.length) {
    return (
      <NavLink to="/profile" className={nameClass} title={t('nav.profile')}>
        {name}
      </NavLink>
    )
  }
  return (
    <div className="relative" ref={box}>
      <button type="button" className={clsx(nameClass, open && 'bg-chip')} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        {name}
      </button>
      {open && (
        <div role="menu" className="absolute right-0 z-40 mt-1 max-h-[75vh] w-80 overflow-y-auto rounded-card border border-line bg-white p-3 shadow-xl">
          <NavLink to="/profile" className="block rounded-control px-2 py-1.5 text-sm hover:bg-chip" onClick={() => setOpen(false)}>
            {t('nav.profile')}
          </NavLink>
          <div className="my-2 border-t border-line" />
          <p className="font-semibold">{t('dev.switch')}</p>
          <p className="mb-3 text-xs text-warn">{t('dev.note')}</p>
          <RoleGroups users={users.data} current={me.login} onPick={(login) => signIn.mutate(login, { onSuccess: () => setOpen(false) })} busy={signIn.isPending} />
          <div className="mt-2 empty:hidden">
            <ErrorNote error={signIn.error} />
          </div>
        </div>
      )}
    </div>
  )
}
