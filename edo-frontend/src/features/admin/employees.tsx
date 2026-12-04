import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router'

import { api, query } from '@/api/client'
import { Button, Card, Crumbs, ErrorNote, Field, FilterSelect, Pager, Pill, QueryState, formatDate, inputClass } from '@/components/ui'
import { Icon } from '@/components/icons'
import { DateInput } from '@/components/date-input'
import { LANGUAGES } from '@/i18n'

import { Ask, Check, FormModal } from './common'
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
      </div>
      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
      {!!list.data?.items.length && (
        <>
          <div className="ox">
            <table className="gt">
              <thead>
                <tr>
                  <th>{t('admin.emp.fullName')}</th>
                  <th>{t('admin.emp.login')}</th>
                  <th>{t('admin.emp.pinfl')}</th>
                  <th>{t('admin.emp.unit')}</th>
                  <th>{t('admin.emp.position')}</th>
                  <th>{t('admin.state')}</th>
                </tr>
              </thead>
              <tbody>
                {list.data.items.map((e) => (
                  <tr key={e.id} className="click" tabIndex={0} onClick={() => void navigate(`/admin/employees/${e.id}`)} onKeyDown={(ev) => ev.key === 'Enter' && void navigate(`/admin/employees/${e.id}`)}>
                    <td className="t-acc font-medium">{e.fullName}</td>
                    <td>{e.login}</td>
                    <td className="num">{e.pinfl}</td>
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
  const input = (key: keyof typeof f, label: string, props: Record<string, unknown> = {}) => (
    <Field label={label}>
      <input className={inputClass} value={f[key]} onChange={(e) => setF({ ...f, [key]: e.target.value })} {...props} />
    </Field>
  )
  return (
    <FormModal title={employee ? employee.fullName : `${t('admin.section.employees')} — ${t('admin.add')}`} onClose={onClose} onSubmit={() => save.mutate()} pending={save.isPending} error={save.error}>
        {input('fullName', t('admin.emp.fullName'), { required: true })}
        <div className="grid grid-cols-2 gap-2">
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
    </FormModal>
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
    <div className="grid grid-cols-2 gap-2">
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
  const [removing, setRemoving] = useState<{ title: string; url: string } | null>(null)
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
          <Pill tone="neutral">{t(e.hasPassword ? 'admin.emp.hasPassword' : 'admin.emp.noPassword')}</Pill>
          <div className="row ml-auto">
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
        {note && <p className="note chip mt-3">{note}</p>}
        {dialog === null && !!act.error && (
          <div className="mt-3">
            <ErrorNote error={act.error} />
          </div>
        )}
        <dl className="info mt-4 gap-x-6 gap-y-1.5 md:grid-cols-[auto_1fr_auto_1fr]">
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
              <dt>{label}</dt>
              <dd>{value || '—'}</dd>
            </div>
          ))}
        </dl>
      </section>

      <Card title={t('admin.emp.workplaces')} actions={active && <Button onClick={() => (setWp({ unitId: '', positionId: '', startDate: '', isPrimary: true }), setDialog('workplace'))}>{t('admin.emp.addWorkplace')}</Button>}>
        {e.employments.length === 0 ? (
          <p className="muted">{t('app.empty')}</p>
        ) : (
          <div className="ox">
            <table className="gt">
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
                  <tr key={w.id} className={w.endDate ? 'gone' : undefined}>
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
          </div>
        )}
      </Card>

      <Card title={t('admin.emp.roles')} actions={active && <Button onClick={() => (setRole({ role: 'EXECUTOR', scopeUnitId: '', validFrom: '', validTo: '' }), setDialog('role'))}>{t('admin.emp.addRole')}</Button>}>
        {e.roles.length === 0 ? (
          <p className="muted">{t('app.empty')}</p>
        ) : (
          <div className="ox">
            <table className="gt">
              <thead>
                <tr>
                  <th>{t('task.role')}</th>
                  <th>{t('admin.emp.scope')}</th>
                  <th>{t('admin.emp.validFrom')}</th>
                  <th>{t('admin.emp.validTo')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {e.roles.map((r) => (
                  <tr key={r.id}>
                    <td>{t(`role.${r.role}`)}</td>
                    <td>{r.scopeName ?? (r.role === 'GIVER' || r.role === 'HEAD' ? t('admin.emp.wholeOrg') : '')}</td>
                    <td>{formatDate(r.validFrom)}</td>
                    <td>{formatDate(r.validTo)}</td>
                    <td>
                      <Button variant="link" disabled={act.isPending} onClick={() => setRemoving({ title: `${t(`role.${r.role}`)}${r.scopeName ? ` — ${r.scopeName}` : ''}`, url: `/role-assignments/${r.id}` })}>
                        {t('admin.delete')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card title={t('admin.emp.identities')} actions={active && <Button onClick={() => (setIdentity({ providerId: '', externalSubject: e.pinfl ?? '' }), setDialog('identity'))}>{t('admin.emp.link')}</Button>}>
        {e.identities.length === 0 ? (
          <p className="muted">{t('app.empty')}</p>
        ) : (
          <div className="ox">
            <table className="gt">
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
                      <Button variant="link" disabled={act.isPending} onClick={() => setRemoving({ title: `${i.providerCode} — ${i.externalSubject}`, url: `/identities/${i.id}` })}>
                        {t('admin.delete')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {removing && (
        <Ask
          danger
          title={t('admin.confirmDelete')}
          text={removing.title}
          okText={t('admin.delete')}
          onClose={() => setRemoving(null)}
          onOk={() => act.mutate({ run: () => api.del(removing.url) })}
        />
      )}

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
              <DateInput value={wp.startDate} onChange={(value) => setWp({ ...wp, startDate: value })} />
            </Field>
            <Check label={t('admin.emp.primary')} checked={wp.isPrimary} onChange={(isPrimary) => setWp({ ...wp, isPrimary })} />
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
            <div className="grid grid-cols-2 gap-2">
              <Field label={t('admin.emp.validFrom')}>
                <DateInput value={role.validFrom} onChange={(value) => setRole({ ...role, validFrom: value })} />
              </Field>
              <Field label={t('admin.emp.validTo')}>
                <DateInput value={role.validTo} onChange={(value) => setRole({ ...role, validTo: value })} />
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
