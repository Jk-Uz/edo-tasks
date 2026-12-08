import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router'

import { api, query } from '@/api/client'
import { USER_ROLES, type UserRole } from '@/api/types'
import { Button, Card, Crumbs, ErrorNote, Field, FilterSelect, Pager, Pill, QueryState, formatDate, inputClass } from '@/components/ui'
import { Icon } from '@/components/icons'

import { Ask, Check, FormModal } from './common'
import { UnitOptions, useUnits } from './structure'

type Employee = {
  id: number
  fullName: string
  login: string
  email: string | null
  phone: string | null
  pinfl: string | null
  locale: string
  status: 'ACTIVE' | 'LEFT'
  hasPassword: boolean
  unitId: number | null
  unitName: string | null
  blockId: number | null
  blockName: string | null
  /** Null only for a person the migration could not give a role. */
  role: UserRole | null
  /** Every role the person holds, strongest first (a deputy is not also listed as executor). */
  userRoles: UserRole[]
  /** 'URBAN': the role comes from the person's urban.uz account and is changed there. */
  roleSource: 'URBAN' | null
}
type Detail = Employee & {
  employments: { id: number; unitId: number; unitName: string; startDate: string; endDate: string | null; isPrimary: boolean }[]
}

const SIZE = 20

/** The bo'lim with its block, when the person sits in a bo'lim rather than in the block itself. */
const unitText = (e: Pick<Employee, 'unitName' | 'blockName'>) => (e.blockName && e.unitName && e.blockName !== e.unitName ? `${e.blockName} › ${e.unitName}` : e.unitName)

/** Warnings for people the migration left incomplete: no JShShIR (no SSO sign-in) or no bo'lim. */
function Gaps({ e }: { e: Pick<Employee, 'pinfl' | 'unitId'> }) {
  const { t } = useTranslation()
  return (
    <>
      {!e.pinfl && <Pill tone="warn">{t('admin.emp.noPinfl')}</Pill>}
      {!e.unitId && <Pill tone="warn">{t('admin.emp.noUnit')}</Pill>}
    </>
  )
}

export function EmployeesPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [status, setStatus] = useState('ACTIVE')
  const [role, setRole] = useState('')
  const [page, setPage] = useState(0)
  const [adding, setAdding] = useState(false)

  const list = useQuery({
    queryKey: ['admin', 'employees', q, status, role, page, i18n.language],
    queryFn: () => api.page<Employee>('/employees' + query({ q, status, role, page, size: SIZE })),
    placeholderData: keepPreviousData,
  })

  return (
    <Card title={t('admin.section.employees')} actions={<Button variant="primary" onClick={() => setAdding(true)}>{t('admin.add')}</Button>}>
      <div className="row mb-3">
        <label className="srch">
          <Icon name="search" />
          <input
          placeholder={t('admin.emp.search')}
          aria-label={t('app.search')}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              setQ(e.currentTarget.value)
              setPage(0)
            }
          }}
          onBlur={(e) => {
            setQ(e.target.value)
            setPage(0)
          }}
          />
        </label>
        <FilterSelect
          label={t('admin.state')}
          icon="status"
          value={status}
          onChange={(v) => {
            setStatus(v)
            setPage(0)
          }}
          options={(['ACTIVE', 'LEFT'] as const).map((s) => ({ value: s, label: t(`admin.emp.status.${s}`) }))}
        />
        <FilterSelect
          label={t('admin.emp.role')}
          icon="user"
          value={role}
          onChange={(v) => {
            setRole(v)
            setPage(0)
          }}
          options={USER_ROLES.map((r) => ({ value: r, label: t(`userRole.${r}`) }))}
        />
      </div>
      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
      {!!list.data?.items.length && (
        <>
          <div className="ox">
            <table className="gt">
              <thead>
                <tr>
                  <th>{t('admin.emp.fullName')}</th>
                  <th>{t('admin.emp.unit')}</th>
                  <th>{t('admin.emp.role')}</th>
                  <th>{t('admin.emp.phone')}</th>
                  <th>{t('admin.state')}</th>
                </tr>
              </thead>
              <tbody>
                {list.data.items.map((e) => (
                  <tr key={e.id} className="click" tabIndex={0} onClick={() => void navigate(`/admin/employees/${e.id}`)} onKeyDown={(ev) => ev.key === 'Enter' && void navigate(`/admin/employees/${e.id}`)}>
                    <td>
                      <span className="t-acc font-medium">{e.fullName}</span> <Gaps e={e} />
                    </td>
                    <td>{unitText(e)}</td>
                    <td>{rolesText(e.userRoles, t)}</td>
                    <td className="num whitespace-nowrap">{e.phone}</td>
                    <td>
                      <Pill tone={e.status === 'ACTIVE' ? 'ok' : 'neutral'}>{t(`admin.emp.status.${e.status}`)}</Pill>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Pager page={page} size={SIZE} total={list.data.total} onPage={setPage} />
        </>
      )}
      {adding && <EmployeeForm onClose={() => setAdding(false)} onSaved={(e) => void navigate(`/admin/employees/${e.id}`)} />}
    </Card>
  )
}

/** The five fields of a person (spec §4.2): used to register one and to edit one. */
function EmployeeForm({ employee, onClose, onSaved }: { employee?: Employee; onClose: () => void; onSaved: (e: Detail) => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const units = useUnits(i18n.language)
  const [f, setF] = useState({
    fullName: employee?.fullName ?? '',
    phone: employee?.phone ?? '',
    pinfl: employee?.pinfl ?? '',
    userRoles: (employee?.userRoles.length ? employee.userRoles : ['EXECUTOR']) as UserRole[],
    unitId: (employee?.unitId ?? '') as number | '',
  })
  const fromUrban = employee?.roleSource === 'URBAN'
  const rolesFromUrban = useRolesFromUrban()
  const deputy = f.userRoles.includes('DEPUTY')
  const toggle = (r: UserRole, on: boolean) => {
    const next = on ? [...f.userRoles, r] : f.userRoles.filter((x) => x !== r)
    // At least one role; the server orders them and drops EXECUTOR next to DEPUTY.
    if (next.length) setF({ ...f, userRoles: USER_ROLES.filter((x) => next.includes(x)) })
  }
  const save = useMutation({
    mutationFn: () => {
      const { userRoles, ...rest } = f
      // With urban.uz sign-in on, roles come from there only: the form sends none.
      const body = { ...rest, ...(rolesFromUrban ? {} : { userRoles }), fullName: f.fullName.trim(), phone: f.phone.trim(), pinfl: f.pinfl.trim() }
      if (!employee) return api.post<Detail>('/employees', body)
      // On edit only what changed is sent: a role or bo'lim sent again would be a no-op at best.
      const was: Record<string, unknown> = { fullName: employee.fullName, phone: employee.phone ?? '', pinfl: employee.pinfl ?? '', userRoles: employee.userRoles, unitId: employee.unitId ?? '' }
      const same = (a: unknown, b: unknown) => (Array.isArray(a) && Array.isArray(b) ? a.join() === b.join() : a === b)
      const changed = Object.fromEntries(Object.entries(body).filter(([k, v]) => !same(v, was[k])))
      return api.patch<Detail>(`/employees/${employee.id}`, changed)
    },
    onSuccess: (e) => {
      void qc.invalidateQueries({ queryKey: ['admin', 'employees'] })
      void qc.invalidateQueries({ queryKey: ['admin', 'employee'] })
      void qc.invalidateQueries({ queryKey: ['admin', 'units'] })
      onSaved(e)
    },
  })
  return (
    <FormModal title={employee ? employee.fullName : `${t('admin.section.employees')} — ${t('admin.add')}`} onClose={onClose} onSubmit={() => save.mutate()} pending={save.isPending} error={save.error}>
      <Field label={t('admin.emp.fullName')}>
        <input className={inputClass} required maxLength={200} value={f.fullName} onChange={(e) => setF({ ...f, fullName: e.target.value })} />
      </Field>
      <div className="grid grid-cols-2 gap-2">
        <Field label={t('admin.emp.phone')}>
          <input className={inputClass} type="tel" required autoComplete="off" placeholder="+998 90 123 45 67" value={f.phone} onChange={(e) => setF({ ...f, phone: e.target.value })} />
        </Field>
        <Field label={t('admin.emp.pinfl')}>
          <input
            className={inputClass}
            required
            inputMode="numeric"
            autoComplete="off"
            pattern="\d{14}"
            maxLength={14}
            title={t('admin.emp.pinflHint')}
            placeholder={t('admin.emp.pinflHint')}
            value={f.pinfl}
            onChange={(e) => setF({ ...f, pinfl: e.target.value.replace(/\D/g, '') })}
          />
        </Field>
        <Field label={t('admin.emp.unit')}>
          <select className={inputClass} required value={f.unitId} onChange={(e) => setF({ ...f, unitId: e.target.value ? Number(e.target.value) : '' })}>
            <option value="">{t('new.choose')}</option>
            <UnitOptions units={units.data} keep={employee?.unitId} />
          </select>
        </Field>
      </div>
      {rolesFromUrban ? (
        <div className="field">
          <span>{t('admin.emp.roles')}</span>
          <p>{employee ? rolesText(employee.userRoles, t) : '—'}</p>
          <small className="t-mut">{t('admin.emp.rolesFromUrban')}</small>
        </div>
      ) : (
        <fieldset className="field" disabled={fromUrban} title={fromUrban ? t('admin.emp.roleFromUrban') : undefined}>
          <span>{t('admin.emp.roles')}</span>
          <div className="row flex-wrap gap-x-4 gap-y-1">
            {USER_ROLES.map((r) => (
              <Check
                key={r}
                label={t(`userRole.${r}`)}
                // A deputy executes anyway: shown as included, not as a choice of its own.
                checked={f.userRoles.includes(r) || (r === 'EXECUTOR' && deputy)}
                onChange={(on) => (r === 'EXECUTOR' && deputy ? undefined : toggle(r, on))}
              />
            ))}
          </div>
          {fromUrban && <small className="t-mut">{t('admin.emp.roleFromUrban')}</small>}
        </fieldset>
      )}
      <ErrorNote error={units.error} />
    </FormModal>
  )
}

type Dialog = 'edit' | 'password' | 'dismiss' | null

export function EmployeeDetailPage() {
  const { id } = useParams()
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<Dialog>(null)
  const [note, setNote] = useState<string | null>(null)

  const key = ['admin', 'employee', id, i18n.language]
  const emp = useQuery({ queryKey: key, queryFn: () => api.get<Detail>(`/employees/${id}`) })
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'employee'] })
    void qc.invalidateQueries({ queryKey: ['admin', 'employees'] })
    void qc.invalidateQueries({ queryKey: ['admin', 'units'] })
  }
  const close = () => {
    setDialog(null)
    act.reset()
  }
  // One mutation for every small action on this page; each says what to do when it succeeds.
  const act = useMutation({
    mutationFn: (a: { run: () => Promise<unknown>; then?: (result: unknown) => void }) => a.run().then((r) => (a.then?.(r), r)),
    onSuccess: () => {
      refresh()
      setDialog(null)
    },
  })

  const [password, setPassword] = useState('')

  if (!emp.data) return <QueryState loading={emp.isLoading} error={emp.error} onRetry={() => void emp.refetch()} />
  const e = emp.data
  const active = e.status === 'ACTIVE'
  const admin = e.userRoles.includes('ADMIN')
  const base = `/employees/${e.id}`

  const form = (title: string, body: ReactNode, onSubmit: () => void) => (
    <FormModal title={title} onClose={close} onSubmit={onSubmit} pending={act.isPending} error={act.error}>
      {body}
    </FormModal>
  )

  return (
    <>
      <Crumbs to="/admin/employees" label={t('admin.section.employees')} current={e.fullName} />
      <section className="card">
        <div className="row gap-3">
          <h2 className="text-2xl">{e.fullName}</h2>
          <Pill tone={active ? 'ok' : 'neutral'}>{t(`admin.emp.status.${e.status}`)}</Pill>
          {e.userRoles.map((r) => (
            <Pill key={r} tone="info">
              {t(`userRole.${r}`)}
            </Pill>
          ))}
          {e.roleSource === 'URBAN' && <Pill tone="neutral">{t('admin.emp.roleFromUrbanShort')}</Pill>}
          {/* Only an administrator signs in with a password (D7); everyone else through SSO. */}
          {admin && <Pill tone="neutral">{t(e.hasPassword ? 'admin.emp.hasPassword' : 'admin.emp.noPassword')}</Pill>}
          <Gaps e={e} />
          <div className="row ml-auto">
            {active && <Button onClick={() => setDialog('edit')}>{t('admin.edit')}</Button>}
            {active && admin && <Button onClick={() => (setPassword(''), setDialog('password'))}>{t('admin.emp.setPassword')}</Button>}
            {active && (
              <Button disabled={act.isPending} onClick={() => act.mutate({ run: () => api.post(`${base}/sessions/revoke`) })}>
                {t('admin.emp.revoke')}
              </Button>
            )}
            {active && (
              <Button variant="danger" onClick={() => setDialog('dismiss')}>
                {t('admin.emp.dismiss')}
              </Button>
            )}
          </div>
        </div>
        {note && <p className="note chip mt-3">{note}</p>}
        {dialog === null && !!act.error && (
          <div className="mt-3">
            <ErrorNote error={act.error} />
          </div>
        )}
        <dl className="info mt-4 gap-x-6 gap-y-1.5 md:grid-cols-[auto_1fr_auto_1fr]">
          {(
            [
              [t('admin.emp.phone'), e.phone],
              [t('admin.emp.pinfl'), e.pinfl],
              [t('admin.emp.roles'), e.userRoles.length ? rolesText(e.userRoles, t) : null],
              [t('admin.emp.unit'), unitText(e)],
              ...(admin ? [[t('admin.emp.login'), e.login] as const] : []),
            ] as const
          ).map(([label, value]) => (
            <div key={label} className="contents">
              <dt>{label}</dt>
              <dd>{value || '—'}</dd>
            </div>
          ))}
        </dl>
      </section>

      {/* Read-only: a transfer is made by changing the bo'lim in the edit dialog. */}
      <Card title={t('admin.emp.workplaces')}>
        {e.employments.length === 0 ? (
          <p className="muted">{t('app.empty')}</p>
        ) : (
          <div className="ox">
            <table className="gt">
              <thead>
                <tr>
                  <th>{t('admin.emp.unit')}</th>
                  <th>{t('admin.emp.start')}</th>
                  <th>{t('admin.emp.end')}</th>
                </tr>
              </thead>
              <tbody>
                {e.employments.map((w) => (
                  <tr key={w.id} className={w.endDate ? 'gone' : undefined}>
                    <td>
                      {w.unitName} {!w.isPrimary && <Pill tone="neutral">{t('admin.emp.secondary')}</Pill>}
                    </td>
                    <td>{formatDate(w.startDate)}</td>
                    <td>{formatDate(w.endDate)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {dialog === 'edit' && <EmployeeForm employee={e} onClose={close} onSaved={close} />}

      {dialog === 'password' &&
        form(
          t('admin.emp.setPassword'),
          <Field label={t('admin.emp.password')}>
            <input type="password" className={inputClass} autoComplete="new-password" required minLength={10} value={password} onChange={(ev) => setPassword(ev.target.value)} />
          </Field>,
          () => act.mutate({ run: () => api.post(`${base}/password`, { password }) }),
        )}

      {dialog === 'dismiss' && (
        <Ask
          danger
          title={t('admin.emp.dismissTitle')}
          text={t('admin.emp.confirmDismiss')}
          okText={t('admin.emp.dismiss')}
          onClose={close}
          onOk={() =>
            act.mutate({
              run: () => api.post<{ tasksToReassign: number }>(`${base}/dismiss`),
              then: (r) => setNote(t('admin.emp.dismissed', { tasks: (r as { tasksToReassign: number }).tasksToReassign })),
            })
          }
        />
      )}
    </>
  )
}

/** The person's roles as text, strongest first: "Nazoratchi, Ijrochi". */
function rolesText(roles: UserRole[], t: (k: string) => string) {
  return roles.length ? roles.map((r) => t(`userRole.${r}`)).join(', ') : '—'
}

/** With the urban.uz sign-in on, roles come only from the EDO_* roles there, not from this form. */
function useRolesFromUrban() {
  const { i18n } = useTranslation()
  const providers = useQuery({ queryKey: ['providers', i18n.language], queryFn: () => api.get<{ code: string }[]>('/auth/providers') })
  return !!providers.data?.some((p) => p.code === 'urban')
}
