import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'

import { api, query } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, Pager, Pill, QueryState, formatDate, inputClass } from '@/components/ui'
import { LANGUAGES } from '@/i18n'

import { indent, useOrgData, useUnits } from './structure'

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
  unitName: string | null
  positionName: string | null
}
type Detail = Employee & {
  employments: { id: number; unitName: string; positionName: string; startDate: string; endDate: string | null; isPrimary: boolean }[]
  roles: { id: number; role: string; scopeName: string | null; validFrom: string | null; validTo: string | null }[]
  identities: { id: number; providerCode: string; externalSubject: string }[]
}

const SIZE = 20

export function EmployeesPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [status, setStatus] = useState('ACTIVE')
  const [page, setPage] = useState(0)
  const [adding, setAdding] = useState(false)

  const list = useQuery({
    queryKey: ['admin', 'employees', q, status, page, i18n.language],
    queryFn: () => api.page<Employee>('/employees' + query({ q, status, page, size: SIZE })),
    placeholderData: keepPreviousData,
  })

  return (
    <Card title={t('admin.section.employees')} actions={<Button variant="primary" onClick={() => setAdding(true)}>{t('admin.add')}</Button>}>
      <div className="mb-3 flex flex-wrap gap-2">
        <input
          className={inputClass + ' max-w-72'}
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
        <select
          className={inputClass + ' max-w-44'}
          aria-label={t('admin.state')}
          value={status}
          onChange={(e) => {
            setStatus(e.target.value)
            setPage(0)
          }}
        >
          <option value="">{t('app.all')}</option>
          <option value="ACTIVE">{t('admin.emp.status.ACTIVE')}</option>
          <option value="LEFT">{t('admin.emp.status.LEFT')}</option>
        </select>
      </div>
      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
      {!!list.data?.items.length && (
        <>
          <div className="overflow-x-auto">
            <table className="grid-table">
              <thead>
                <tr>
                  <th>{t('admin.emp.fullName')}</th>
                  <th>{t('admin.emp.login')}</th>
                  <th>{t('admin.emp.unit')}</th>
                  <th>{t('admin.emp.position')}</th>
                  <th>{t('admin.state')}</th>
                </tr>
              </thead>
              <tbody>
                {list.data.items.map((e) => (
                  <tr key={e.id} className="clickable" tabIndex={0} onClick={() => void navigate(`/admin/employees/${e.id}`)} onKeyDown={(ev) => ev.key === 'Enter' && void navigate(`/admin/employees/${e.id}`)}>
                    <td className="font-medium text-accent">{e.fullName}</td>
                    <td>{e.login}</td>
                    <td>{e.unitName}</td>
                    <td>{e.positionName}</td>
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

/** Personal data: used to register a person and to edit one. */
function EmployeeForm({ employee, onClose, onSaved }: { employee?: Employee; onClose: () => void; onSaved: (e: Detail) => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [f, setF] = useState({
    fullName: employee?.fullName ?? '',
    login: employee?.login ?? '',
    email: employee?.email ?? '',
    phone: employee?.phone ?? '',
    pinfl: employee?.pinfl ?? '',
    locale: employee?.locale ?? 'uz',
    password: '',
  })
  const save = useMutation({
    mutationFn: () => {
      const { login, password, ...rest } = f
      return employee ? api.patch<Detail>(`/employees/${employee.id}`, rest) : api.post<Detail>('/employees', { ...rest, login, ...(password ? { password } : {}) })
    },
    onSuccess: (e) => {
      void qc.invalidateQueries({ queryKey: ['admin', 'employees'] })
      void qc.invalidateQueries({ queryKey: ['admin', 'employee'] })
      onSaved(e)
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  const input = (key: keyof typeof f, label: string, props: Record<string, unknown> = {}) => (
    <Field label={label}>
      <input className={inputClass} value={f[key]} onChange={(e) => setF({ ...f, [key]: e.target.value })} {...props} />
    </Field>
  )
  return (
    <Modal title={employee ? employee.fullName : `${t('admin.section.employees')} — ${t('admin.add')}`} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-3">
        {input('fullName', t('admin.emp.fullName'), { required: true })}
        <div className="grid gap-2 md:grid-cols-2">
          {input('login', t('admin.emp.login'), { required: true, disabled: !!employee })}
          {input('pinfl', t('admin.emp.pinfl'), { inputMode: 'numeric', maxLength: 14 })}
          {input('email', t('admin.emp.email'), { type: 'email' })}
          {input('phone', t('admin.emp.phone'))}
          <Field label={t('admin.emp.locale')}>
            <select className={inputClass} value={f.locale} onChange={(e) => setF({ ...f, locale: e.target.value })}>
              {LANGUAGES.map((l) => (
                <option key={l.code} value={l.code}>
                  {l.label}
                </option>
              ))}
            </select>
          </Field>
          {!employee && input('password', t('admin.emp.password'), { type: 'password', autoComplete: 'new-password' })}
        </div>
        <ErrorNote error={save.error} />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('app.cancel')}</Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {t('app.save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

/** Picks a unit: the organisation first, then one of its units. */
function UnitSelect({ value, onChange, allowNone }: { value: number | ''; onChange: (id: number | '') => void; allowNone?: string }) {
  const { t, i18n } = useTranslation()
  const { orgs } = useOrgData(i18n.language)
  const [orgId, setOrgId] = useState<number>()
  const org = orgId ?? orgs.data?.[0]?.id
  const units = useUnits(org, i18n.language)
  return (
    <div className="grid gap-2 md:grid-cols-2">
      <select className={inputClass} aria-label={t('admin.st.organization')} value={org ?? ''} onChange={(e) => (setOrgId(Number(e.target.value)), onChange(''))}>
        {orgs.data?.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
      <select className={inputClass} aria-label={t('admin.emp.unit')} required={!allowNone} value={value} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : '')}>
        <option value="">{allowNone ?? t('new.choose')}</option>
        {units.data?.filter((u) => u.active).map((u) => (
          <option key={u.id} value={u.id}>
            {indent(u.depth)}
            {u.label}
          </option>
        ))}
      </select>
    </div>
  )
}

type Dialog = 'edit' | 'workplace' | 'role' | 'password' | 'dismiss' | 'identity' | null

export function EmployeeDetailPage() {
  const { id } = useParams()
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<Dialog>(null)
  const [note, setNote] = useState<string | null>(null)
  const { positions } = useOrgData(i18n.language)

  const key = ['admin', 'employee', id, i18n.language]
  const emp = useQuery({ queryKey: key, queryFn: () => api.get<Detail>(`/employees/${id}`) })
  const providers = useQuery({ queryKey: ['admin', 'providers'], queryFn: () => api.get<{ id: number; code: string; type: string }[]>('/admin/auth-providers/'), enabled: dialog === 'identity' })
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

  const [wp, setWp] = useState<{ unitId: number | ''; positionId: number | ''; startDate: string; isPrimary: boolean }>({ unitId: '', positionId: '', startDate: '', isPrimary: true })
  const [role, setRole] = useState<{ role: string; scopeUnitId: number | ''; validFrom: string; validTo: string }>({ role: 'EXECUTOR', scopeUnitId: '', validFrom: '', validTo: '' })
  const [password, setPassword] = useState('')
  const [identity, setIdentity] = useState<{ providerId: number | ''; externalSubject: string }>({ providerId: '', externalSubject: '' })

  if (!emp.data) return <QueryState loading={emp.isLoading} error={emp.error} onRetry={() => void emp.refetch()} />
  const e = emp.data
  const active = e.status === 'ACTIVE'
  const base = `/employees/${e.id}`
  const scoped = role.role === 'GIVER' || role.role === 'HEAD' // executor and administrator take no scope

  const form = (title: string, body: ReactNode, onSubmit: () => void) => (
    <Modal title={title} onClose={close}>
      <form
        className="flex flex-col gap-3"
        onSubmit={(ev) => {
          ev.preventDefault()
          onSubmit()
        }}
      >
        {body}
        <ErrorNote error={act.error} />
        <div className="flex justify-end gap-2">
          <Button onClick={close}>{t('app.cancel')}</Button>
          <Button type="submit" variant="primary" disabled={act.isPending}>
            {t('app.save')}
          </Button>
        </div>
      </form>
    </Modal>
  )

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <div className="flex flex-wrap items-center gap-3">
          <Link to="/admin/employees" className="text-accent hover:underline">
            ← {t('app.back')}
          </Link>
          <h1 className="text-xl font-semibold">{e.fullName}</h1>
          <Pill tone={active ? 'ok' : 'neutral'}>{t(`admin.emp.status.${e.status}`)}</Pill>
          <Pill tone="neutral">{t(e.hasPassword ? 'admin.emp.hasPassword' : 'admin.emp.noPassword')}</Pill>
          <div className="ml-auto flex flex-wrap gap-2">
            <Button onClick={() => setDialog('edit')}>{t('admin.edit')}</Button>
            {active && <Button onClick={() => (setPassword(''), setDialog('password'))}>{t('admin.emp.setPassword')}</Button>}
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
        {note && <p className="mt-3 rounded-control bg-chip px-3 py-2 text-nav">{note}</p>}
        {dialog === null && (
          <div className="mt-2 empty:hidden">
            <ErrorNote error={act.error} />
          </div>
        )}
        <dl className="mt-4 grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 md:grid-cols-[auto_1fr_auto_1fr]">
          {(
            [
              [t('admin.emp.login'), e.login],
              [t('admin.emp.pinfl'), e.pinfl],
              [t('admin.emp.email'), e.email],
              [t('admin.emp.phone'), e.phone],
              [t('admin.emp.unit'), e.unitName],
              [t('admin.emp.position'), e.positionName],
            ] as const
          ).map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-muted">{label}</dt>
              <dd>{value || '—'}</dd>
            </div>
          ))}
        </dl>
      </Card>

      <Card title={t('admin.emp.workplaces')} actions={active && <Button onClick={() => (setWp({ unitId: '', positionId: '', startDate: '', isPrimary: true }), setDialog('workplace'))}>{t('admin.emp.addWorkplace')}</Button>}>
        {e.employments.length === 0 ? (
          <p className="text-muted">{t('app.empty')}</p>
        ) : (
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('admin.emp.unit')}</th>
                <th>{t('admin.emp.position')}</th>
                <th>{t('admin.emp.start')}</th>
                <th>{t('admin.emp.end')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {e.employments.map((w) => (
                <tr key={w.id} className={w.endDate ? 'text-muted' : ''}>
                  <td>
                    {w.unitName} <Pill tone={w.isPrimary ? 'info' : 'neutral'}>{t(w.isPrimary ? 'admin.emp.primary' : 'admin.emp.secondary')}</Pill>
                  </td>
                  <td>{w.positionName}</td>
                  <td>{formatDate(w.startDate)}</td>
                  <td>{formatDate(w.endDate)}</td>
                  <td>
                    {!w.endDate && active && (
                      <Button variant="link" disabled={act.isPending} onClick={() => act.mutate({ run: () => api.patch(`/employments/${w.id}`, {}) })}>
                        {t('admin.emp.endNow')}
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card title={t('admin.emp.roles')} actions={active && <Button onClick={() => (setRole({ role: 'EXECUTOR', scopeUnitId: '', validFrom: '', validTo: '' }), setDialog('role'))}>{t('admin.emp.addRole')}</Button>}>
          {e.roles.length === 0 ? (
            <p className="text-muted">{t('app.empty')}</p>
          ) : (
            <table className="grid-table">
              <thead>
                <tr>
                  <th>{t('task.role')}</th>
                  <th>{t('admin.emp.scope')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {e.roles.map((r) => (
                  <tr key={r.id}>
                    <td>{t(`role.${r.role}`)}</td>
                    <td>
                      {r.scopeName ?? (r.role === 'GIVER' || r.role === 'HEAD' ? t('admin.emp.wholeOrg') : '')}
                      {(r.validFrom || r.validTo) && (
                        <span className="ml-2 text-xs text-muted">
                          {formatDate(r.validFrom)} – {formatDate(r.validTo)}
                        </span>
                      )}
                    </td>
                    <td>
                      <Button variant="link" disabled={act.isPending} onClick={() => window.confirm(t('admin.confirmDelete')) && act.mutate({ run: () => api.del(`/role-assignments/${r.id}`) })}>
                        {t('admin.delete')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>

        <Card title={t('admin.emp.identities')} actions={active && <Button onClick={() => (setIdentity({ providerId: '', externalSubject: e.pinfl ?? '' }), setDialog('identity'))}>{t('admin.emp.link')}</Button>}>
          {e.identities.length === 0 ? (
            <p className="text-muted">{t('app.empty')}</p>
          ) : (
            <table className="grid-table">
              <thead>
                <tr>
                  <th>{t('admin.emp.provider')}</th>
                  <th>{t('admin.emp.subject')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {e.identities.map((i) => (
                  <tr key={i.id}>
                    <td>{i.providerCode}</td>
                    <td className="break-all">{i.externalSubject}</td>
                    <td>
                      <Button variant="link" disabled={act.isPending} onClick={() => window.confirm(t('admin.confirmDelete')) && act.mutate({ run: () => api.del(`/identities/${i.id}`) })}>
                        {t('admin.delete')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      </div>

      {dialog === 'edit' && <EmployeeForm employee={e} onClose={close} onSaved={close} />}

      {dialog === 'workplace' &&
        form(
          t('admin.emp.addWorkplace'),
          <>
            <Field label={t('admin.emp.unit')}>
              <UnitSelect value={wp.unitId} onChange={(unitId) => setWp({ ...wp, unitId })} />
            </Field>
            <Field label={t('admin.emp.position')}>
              <select className={inputClass} required value={wp.positionId} onChange={(ev) => setWp({ ...wp, positionId: Number(ev.target.value) })}>
                <option value="">{t('new.choose')}</option>
                {positions.data?.filter((p) => p.active).map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={t('admin.emp.start')}>
              <input type="date" className={inputClass} value={wp.startDate} onChange={(ev) => setWp({ ...wp, startDate: ev.target.value })} />
            </Field>
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={wp.isPrimary} onChange={(ev) => setWp({ ...wp, isPrimary: ev.target.checked })} />
              {t('admin.emp.primary')}
            </label>
          </>,
          () =>
            act.mutate({
              run: () => api.post<{ suggestedRole: string | null }>(`${base}/employments`, wp),
              // The position suggests a role; the administrator decides whether to give it (BR-087).
              then: (r) => {
                const s = (r as { suggestedRole: string | null }).suggestedRole
                setNote(s && !e.roles.some((x) => x.role === s) ? t('admin.emp.suggested', { role: t(`role.${s}`) }) : null)
              },
            }),
        )}

      {dialog === 'role' &&
        form(
          t('admin.emp.addRole'),
          <>
            <Field label={t('task.role')}>
              <select className={inputClass} value={role.role} onChange={(ev) => setRole({ ...role, role: ev.target.value, scopeUnitId: '' })}>
                {['EXECUTOR', 'GIVER', 'HEAD', 'ADMIN'].map((r) => (
                  <option key={r} value={r}>
                    {t(`role.${r}`)}
                  </option>
                ))}
              </select>
            </Field>
            {scoped && (
              <Field label={t('admin.emp.scope')}>
                <UnitSelect value={role.scopeUnitId} onChange={(scopeUnitId) => setRole({ ...role, scopeUnitId })} allowNone={t('admin.emp.wholeOrg')} />
              </Field>
            )}
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={t('admin.emp.validFrom')}>
                <input type="date" className={inputClass} value={role.validFrom} onChange={(ev) => setRole({ ...role, validFrom: ev.target.value })} />
              </Field>
              <Field label={t('admin.emp.validTo')}>
                <input type="date" className={inputClass} value={role.validTo} onChange={(ev) => setRole({ ...role, validTo: ev.target.value })} />
              </Field>
            </div>
          </>,
          () => act.mutate({ run: () => api.post(`${base}/roles`, { ...role, scopeUnitId: scoped && role.scopeUnitId ? role.scopeUnitId : undefined }), then: () => setNote(null) }),
        )}

      {dialog === 'password' &&
        form(
          t('admin.emp.setPassword'),
          <Field label={t('admin.emp.password')}>
            <input type="password" className={inputClass} autoComplete="new-password" required minLength={10} value={password} onChange={(ev) => setPassword(ev.target.value)} />
          </Field>,
          () => act.mutate({ run: () => api.post(`${base}/password`, { password }) }),
        )}

      {dialog === 'identity' &&
        form(
          t('admin.emp.link'),
          <>
            <Field label={t('admin.emp.provider')}>
              <select className={inputClass} required value={identity.providerId} onChange={(ev) => setIdentity({ ...identity, providerId: Number(ev.target.value) })}>
                <option value="">{t('new.choose')}</option>
                {providers.data?.filter((p) => p.type !== 'LOCAL').map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.code}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={t('admin.emp.subject')}>
              <input className={inputClass} required value={identity.externalSubject} onChange={(ev) => setIdentity({ ...identity, externalSubject: ev.target.value })} />
            </Field>
          </>,
          () => act.mutate({ run: () => api.post(`${base}/identities`, identity) }),
        )}

      {dialog === 'dismiss' && (
        <Modal
          title={`${t('admin.emp.dismiss')} — ${e.fullName}`}
          onClose={close}
          footer={
            <>
              <Button onClick={close}>{t('app.cancel')}</Button>
              <Button
                variant="danger"
                disabled={act.isPending}
                onClick={() =>
                  act.mutate({
                    run: () => api.post<{ tasksToReassign: number }>(`${base}/dismiss`),
                    then: (r) => setNote(t('admin.emp.dismissed', { tasks: (r as { tasksToReassign: number }).tasksToReassign })),
                  })
                }
              >
                {t('admin.emp.dismiss')}
              </Button>
            </>
          }
        >
          <p>{t('admin.emp.confirmDismiss')}</p>
          <ErrorNote error={act.error} />
        </Modal>
      )}
    </div>
  )
}
