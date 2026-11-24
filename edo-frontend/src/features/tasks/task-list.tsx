import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { Employee, TaskForm, TaskItem } from '@/api/types'
import { Button, Card, Pager, Pill, QueryState, inputClass } from '@/components/ui'
import { type Org, type Unit, asTree, indent } from '@/features/admin/structure'
import { hasRole, useMe } from '@/features/auth/auth'

import { type CustomFieldDef, customValueText, pick } from './custom-fields'
import { EmployeePicker } from './employee-picker'
import { DueCell, StatusPill } from './shared'

const SIZE = 20
// The filters behind "More filters" (FR-054); the panel starts open when one of them is set.
const MORE_KEYS = ['docType', 'taskType', 'form', 'from', 'to', 'sort', 'executorId', 'org', 'unitId']
const OWN_KEYS = ['status', 'deadlineGroup', 'q', 'mine', 'needsReassign', 'page', 'sort', 'docType', 'taskType', 'form', 'from', 'to']
const SORTS = ['dueDate', '-dueDate', '-sentAt', 'sentAt', 'number'] as const

/** The task list. Filters live in the address, so a filtered view can be bookmarked or sent to a colleague. */
export function TaskListPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()

  const filters = {
    status: params.get('status') ?? '',
    deadlineGroup: params.get('deadlineGroup') ?? '',
    q: params.get('q') ?? '',
    mine: params.get('mine') === 'true',
    needsReassign: params.get('needsReassign') === 'true',
    page: Number(params.get('page') ?? 0),
  }
  const set = (patch: Record<string, string | boolean>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (v === '' || v === false) next.delete(k)
      else next.set(k, String(v))
    }
    if (!('page' in patch)) next.delete('page')
    setParams(next, { replace: true })
  }

  // Everything in the address goes to the backend, including filters the dashboard adds
  // (executor, unit, period, classification) that have no control on this page.
  const apiParams = new URLSearchParams(params)
  apiParams.set('size', String(SIZE))
  const list = useQuery({
    queryKey: ['tasks', apiParams.toString(), i18n.language],
    queryFn: () => api.page<TaskItem>('/tasks?' + apiParams.toString()),
    placeholderData: keepPreviousData,
  })
  // The installation's own fields: some are list columns, some are filters (set by the administrator).
  const defs = useQuery({ queryKey: ['custom-fields', 'all'], queryFn: () => api.get<CustomFieldDef[]>('/custom-fields/'), staleTime: 300_000 })
  const columns = defs.data?.filter((d) => d.showInList) ?? []
  const filterable = defs.data?.filter((d) => d.filterable && d.type !== 'LONG_TEXT') ?? []
  const lang = i18n.language
  const yesNo: [string, string] = [t('app.yes'), t('app.no')]

  const me = useMe()
  const seesStructure = hasRole(me.data, 'GIVER', 'HEAD', 'ADMIN')
  // A unit filter is "ours" only when it came with its organisation (chosen here); one the
  // dashboard added on its own is shown as an outside filter.
  const own = [
    ...OWN_KEYS,
    ...(seesStructure ? ['executorId', 'org', ...(params.get('org') ? ['unitId'] : [])] : []),
    ...filterable.map((d) => `cf.${d.code}`),
  ]
  const [more, setMore] = useState(() => MORE_KEYS.some((k) => params.has(k)))
  // Until the field definitions arrive, a cf.* key cannot be told apart from an outside filter.
  const extra = !defs.isLoading && [...params.keys()].some((k) => !own.includes(k))
  const exportParams = new URLSearchParams(params)
  exportParams.delete('page')
  exportParams.set('lang', i18n.language)

  return (
    <Card
      title={t('tasks.title')}
      actions={
        // A page navigation, so the browser downloads the file with the session cookie.
        <a href={`/api/v1/reports/tasks.xlsx?${exportParams.toString()}`} className="inline-flex h-8 items-center rounded-control border border-line bg-white px-3 text-sm hover:border-primary hover:text-primary">
          {t('tasksExtra.export')}
        </a>
      }
    >
      {extra && (
        <p className="mb-3 flex flex-wrap items-center gap-3 rounded-control bg-chip px-3 py-2 text-sm text-nav">
          {t('tasksExtra.extraFilter')}
          <button type="button" className="text-accent hover:underline" onClick={() => setParams(new URLSearchParams(), { replace: true })}>
            {t('tasksExtra.clear')}
          </button>
        </p>
      )}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <input
          className={inputClass + ' max-w-64'}
          placeholder={t('tasks.searchHint')}
          aria-label={t('app.search')}
          defaultValue={filters.q}
          onKeyDown={(e) => e.key === 'Enter' && set({ q: e.currentTarget.value })}
          onBlur={(e) => e.target.value !== filters.q && set({ q: e.target.value })}
        />
        <select className={inputClass + ' max-w-44'} aria-label={t('tasks.col.status')} value={filters.status} onChange={(e) => set({ status: e.target.value })}>
          <option value="">{t('tasks.col.status')}: {t('app.all')}</option>
          {(['IN_PROGRESS', 'OVERDUE', 'DONE'] as const).map((s) => (
            <option key={s} value={s}>
              {t(`status.${s}`)}
            </option>
          ))}
        </select>
        <select className={inputClass + ' max-w-56'} aria-label={t('tasks.col.due')} value={filters.deadlineGroup} onChange={(e) => set({ deadlineGroup: e.target.value })}>
          <option value="">{t('tasks.col.due')}: {t('app.all')}</option>
          {(['NEAR', 'TODAY', 'OVERDUE'] as const).map((g) => (
            <option key={g} value={g}>
              {t(`deadline.${g}`)}
            </option>
          ))}
        </select>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={filters.mine} onChange={(e) => set({ mine: e.target.checked })} />
          {t('tasks.mine')}
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={filters.needsReassign} onChange={(e) => set({ needsReassign: e.target.checked })} />
          {t('tasks.needsReassign')}
        </label>
        <Button variant="link" aria-expanded={more} onClick={() => setMore(!more)}>
          {more ? t('tasks.f.less') : t('tasks.f.more')}
        </Button>
      </div>
      {more && <MoreFilters params={params} set={set} seesStructure={seesStructure} />}
      {filterable.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2">
          {filterable.map((d) => (
            <CustomFilter key={d.code} def={d} lang={lang} yesNo={yesNo} all={t('app.all')} value={params.get(`cf.${d.code}`) ?? ''} onChange={(v) => set({ [`cf.${d.code}`]: v })} />
          ))}
        </div>
      )}

      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />

      {!!list.data?.items.length && (
        <>
          <div className="overflow-x-auto">
            <table className="grid-table">
              <thead>
                <tr>
                  <th>{t('tasks.col.number')}</th>
                  <th>{t('tasks.col.summary')}</th>
                  <th>{t('tasks.col.type')}</th>
                  <th>{t('tasks.col.executors')}</th>
                  <th>{t('tasks.col.due')}</th>
                  <th>{t('tasks.col.status')}</th>
                  {columns.map((d) => (
                    <th key={d.code}>{pick(d.label, lang)}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {list.data.items.map((task) => (
                  <tr
                    key={task.id}
                    className="clickable"
                    tabIndex={0}
                    onClick={() => void navigate(`/tasks/${task.id}`)}
                    onKeyDown={(e) => e.key === 'Enter' && void navigate(`/tasks/${task.id}`)}
                  >
                    <td className="font-medium whitespace-nowrap text-accent">{task.number}</td>
                    <td className="min-w-64">
                      {task.summary}
                      {task.needsReassign && (
                        <span className="ml-2">
                          <Pill tone="warn">{t('tasks.needsReassign')}</Pill>
                        </span>
                      )}
                    </td>
                    <td className="text-muted">
                      {task.docType} · {task.taskType} · {task.form}
                    </td>
                    <td>{task.executors}</td>
                    <td>
                      <DueCell dueDate={task.dueDate} daysLeft={task.daysLeft} group={task.deadlineGroup} done={task.status === 'DONE'} />
                    </td>
                    <td>
                      <StatusPill status={task.status} late={task.completedLate} />
                    </td>
                    {columns.map((d) => (
                      <td key={d.code}>{customValueText(d, task.custom?.[d.code], lang, yesNo)}</td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Pager page={filters.page} size={SIZE} total={list.data.total} onPage={(p) => set({ page: String(p) })} />
        </>
      )}
    </Card>
  )
}

/** Classification, due-date range, sort and — for those who see the structure — executor and unit (FR-054). */
function MoreFilters({ params, set, seesStructure }: { params: URLSearchParams; set: (patch: Record<string, string>) => void; seesStructure: boolean }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const qc = useQueryClient()
  const form = useQuery({ queryKey: ['task-form', lang], queryFn: () => api.get<TaskForm>('/task-form') })
  const orgId = params.get('org') ?? ''
  const executorId = params.get('executorId') ?? ''
  const orgs = useQuery({ queryKey: ['orgs', lang], queryFn: () => api.get<Org[]>('/organizations'), enabled: seesStructure })
  const units = useQuery({
    queryKey: ['units', orgId, lang],
    queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${orgId}`)),
    enabled: seesStructure && !!orgId,
  })
  const executor = useQuery({ queryKey: ['employee', executorId, lang], queryFn: () => api.get<Employee>(`/employees/${executorId}`), enabled: seesStructure && !!executorId })

  const select = (key: string, label: string, items: { value: string | number; label: string }[] | undefined, all = true) => (
    <select className={inputClass + ' max-w-56'} aria-label={label} value={params.get(key) ?? ''} onChange={(e) => set({ [key]: e.target.value })}>
      {all && (
        <option value="">
          {label}: {t('app.all')}
        </option>
      )}
      {items?.map((i) => (
        <option key={i.value} value={i.value}>
          {i.label}
        </option>
      ))}
    </select>
  )
  const ref = (items?: { id: number; label: string }[]) => items?.map((i) => ({ value: i.id, label: i.label }))

  return (
    <div className="mb-3 flex flex-col gap-2 rounded-control bg-chip p-3">
      <div className="flex flex-wrap items-center gap-2">
        {select('docType', t('task.docType'), ref(form.data?.docTypes))}
        {select('taskType', t('task.taskType'), ref(form.data?.taskTypes))}
        {select('form', t('task.form'), ref(form.data?.taskForms))}
        <span className="flex items-center gap-2">
          <span className="text-sm text-muted">{t('tasks.col.due')}</span>
          <input type="date" className={inputClass + ' w-36'} aria-label={`${t('tasks.col.due')} ${t('dash.from')}`} value={params.get('from') ?? ''} onChange={(e) => set({ from: e.target.value })} />
          <span className="text-muted">—</span>
          <input type="date" className={inputClass + ' w-36'} aria-label={`${t('tasks.col.due')} ${t('dash.to')}`} value={params.get('to') ?? ''} onChange={(e) => set({ to: e.target.value })} />
        </span>
        <span className="flex items-center gap-2">
          <span className="text-sm text-muted">{t('tasks.f.sort')}</span>
          {select('sort', t('tasks.f.sort'), SORTS.map((s) => ({ value: s === 'dueDate' ? '' : s, label: t(`tasks.f.sorts.${s}`) })), false)}
        </span>
      </div>
      {seesStructure && (
        <div className="flex flex-wrap items-center gap-2">
          {executorId ? (
            <span className="inline-flex h-8 items-center gap-2 rounded-control border border-line bg-white px-2 text-sm">
              {t('tasks.f.executor')}: {executor.data?.fullName ?? '…'}
              <button type="button" className="text-muted hover:text-bad" aria-label={t('tasks.f.remove')} onClick={() => set({ executorId: '' })}>
                ✕
              </button>
            </span>
          ) : (
            <div className="w-64">
              <EmployeePicker onPick={(e) => set({ executorId: String(e.id) })} />
            </div>
          )}
          <select
            className={inputClass + ' max-w-64'}
            aria-label={t('tasks.f.org')}
            value={orgId}
            onChange={async (e) => {
              // Choosing an organisation filters by its top unit straight away; a narrower unit can be picked next.
              const id = e.target.value
              if (!id) return set({ org: '', unitId: '' })
              const list = await qc.fetchQuery({ queryKey: ['units', id, lang], queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${id}`)) })
              const roots = list.filter((u) => u.depth === 0)
              set({ org: id, unitId: roots.length === 1 ? String(roots[0]!.id) : '' })
            }}
          >
            <option value="">
              {t('tasks.f.org')}: {t('app.all')}
            </option>
            {orgs.data?.map((o) => (
              <option key={o.id} value={o.id}>
                {o.label}
              </option>
            ))}
          </select>
          {orgId && units.data && (
            // The organisation's top unit stands for the whole organisation, so there is no "all" choice.
            <select className={inputClass + ' max-w-80'} aria-label={t('tasks.f.unit')} value={params.get('unitId') ?? ''} onChange={(e) => set({ unitId: e.target.value })}>
              {!params.get('unitId') && <option value="">{t('new.choose')}</option>}
              {units.data.map((u) => (
                <option key={u.id} value={u.id}>
                  {indent(u.depth)}
                  {u.label}
                </option>
              ))}
            </select>
          )}
        </div>
      )}
    </div>
  )
}

/** One filter for a custom field: a choice for select and yes/no fields, an exact value otherwise. */
function CustomFilter({ def, lang, yesNo, all, value, onChange }: { def: CustomFieldDef; lang: string; yesNo: [string, string]; all: string; value: string; onChange: (v: string) => void }) {
  const label = pick(def.label, lang)
  if (def.type === 'SELECT' || def.type === 'MULTI_SELECT' || def.type === 'BOOLEAN') {
    const options = def.type === 'BOOLEAN' ? [{ code: 'true', name: yesNo[0] }, { code: 'false', name: yesNo[1] }] : def.options.map((o) => ({ code: o.code, name: pick(o.label, lang) }))
    return (
      <select className={inputClass + ' max-w-56'} aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">
          {label}: {all}
        </option>
        {options.map((o) => (
          <option key={o.code} value={o.code}>
            {o.name}
          </option>
        ))}
      </select>
    )
  }
  return (
    <input
      key={value}
      type={def.type === 'DATE' ? 'date' : def.type === 'NUMBER' ? 'number' : 'text'}
      className={inputClass + ' max-w-48'}
      placeholder={label}
      aria-label={label}
      title={label}
      defaultValue={value}
      onKeyDown={(e) => e.key === 'Enter' && onChange(e.currentTarget.value)}
      onBlur={(e) => e.target.value !== value && onChange(e.target.value)}
    />
  )
}
