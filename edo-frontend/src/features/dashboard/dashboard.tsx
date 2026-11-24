import { keepPreviousData, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm, TaskItem } from '@/api/types'
import { Button, Card, QueryState, inputClass } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { DueCell } from '@/features/tasks/shared'
import { StructureFilter } from '@/features/tasks/structure-filter'

type Counts = { total: number; done: number; doneLate: number; inProgress: number; overdue: number; percent: number }
type Summary = Counts & { near: number; today: number }
type FormCount = { formId: number; label: string; count: number }
type ExecutorRow = Counts & { employeeId: number; fullName: string; unitName: string | null }
type UnitRow = Counts & { unitId: number; label: string; hasChildren: boolean }

// The filters every figure on the page shares; they live in the address.
// executorId and unitId narrow every figure (FR-041); org only remembers which organisation's
// units the unit list shows.
export const FILTER_KEYS = ['sentFrom', 'sentTo', 'docType', 'taskType', 'form', 'executorId', 'org', 'unitId'] as const

/** The shared filters as a query string fragment (without the leading "?"). */
export function useSharedFilters() {
  const [params, setParams] = useSearchParams()
  const shared = new URLSearchParams()
  for (const k of FILTER_KEYS) {
    const v = params.get(k)
    if (v) shared.set(k, v)
  }
  const setMany = (patch: Record<string, string>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    setParams(next, { replace: true })
  }
  const set = (k: string, v: string) => setMany({ [k]: v })
  const reset = () => setParams(new URLSearchParams(), { replace: true })
  return { params, shared: shared.toString(), set, setMany, reset }
}

/** Joins query fragments, leaving out empty ones. */
export const qs = (...parts: string[]) => parts.filter(Boolean).join('&')

/** Period and classification, in one row above everything they affect. */
export function SharedFilterBar({ extra }: { extra?: ReactNode }) {
  const { t, i18n } = useTranslation()
  const { params, set, setMany, reset } = useSharedFilters()
  const me = useMe()
  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm>('/task-form') })
  const select = (key: string, label: string, items?: { id: number; label: string }[]) => (
    <select className={inputClass + ' max-w-52'} aria-label={label} value={params.get(key) ?? ''} onChange={(e) => set(key, e.target.value)}>
      <option value="">
        {label}: {t('app.all')}
      </option>
      {items?.map((i) => (
        <option key={i.id} value={i.id}>
          {i.label}
        </option>
      ))}
    </select>
  )
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-card bg-white p-3">
      <span className="text-muted">{t('dash.period')}</span>
      <input type="date" className={inputClass + ' max-w-40'} aria-label={`${t('dash.period')} ${t('dash.from')}`} value={params.get('sentFrom') ?? ''} onChange={(e) => set('sentFrom', e.target.value)} />
      <span className="text-muted">—</span>
      <input type="date" className={inputClass + ' max-w-40'} aria-label={`${t('dash.period')} ${t('dash.to')}`} value={params.get('sentTo') ?? ''} onChange={(e) => set('sentTo', e.target.value)} />
      {select('docType', t('task.docType'), form.data?.docTypes)}
      {select('taskType', t('task.taskType'), form.data?.taskTypes)}
      {select('form', t('task.form'), form.data?.taskForms)}
      {extra}
      {hasRole(me.data, 'GIVER', 'HEAD') && (
        <div className="basis-full">
          <StructureFilter params={params} set={setMany} />
        </div>
      )}
      <Button variant="link" className="ml-auto" onClick={reset}>
        {t('dash.reset')}
      </Button>
    </div>
  )
}

const tileTones = {
  neutral: 'text-ink',
  ok: 'text-ok',
  info: 'text-accent',
  warn: 'text-warn',
  bad: 'text-bad',
} as const

/** One figure. It opens the list behind it, so the number can always be checked. */
function Tile({ label, value, note, to, tone = 'neutral' }: { label: string; value: number; note?: string; to: string; tone?: keyof typeof tileTones }) {
  return (
    <Link to={to} className="group flex flex-col justify-between gap-2 rounded-card bg-white p-4 transition-shadow hover:shadow-md focus-visible:shadow-md">
      <span className="text-sm text-muted">{label}</span>
      <span className={clsx('text-3xl font-semibold tabular-nums', tileTones[tone])}>{value}</span>
      <span className="min-h-4 text-xs text-muted">{note}</span>
    </Link>
  )
}

/** Overdue tasks per form: one series, so one hue and no legend; each bar names its form and count. */
function OverdueByForm({ rows, toList }: { rows: FormCount[]; toList: (extra: string) => string }) {
  const { t } = useTranslation()
  const [hover, setHover] = useState<number | null>(null)
  const max = Math.max(1, ...rows.map((r) => r.count))
  if (rows.length === 0) return <p className="text-muted">{t('dash.noOverdue')}</p>
  return (
    <ul className="flex flex-col gap-2" aria-label={t('dash.overdueByForm')}>
      {rows.map((r) => (
        <li key={r.formId} className="relative">
          <Link
            to={toList(`status=OVERDUE&form=${r.formId}`)}
            className="flex flex-col gap-1 rounded-control px-1 py-1.5 hover:bg-chip"
            onMouseEnter={() => setHover(r.formId)}
            onMouseLeave={() => setHover(null)}
            onFocus={() => setHover(r.formId)}
            onBlur={() => setHover(null)}
          >
            <span className="flex items-baseline justify-between gap-2 text-sm">
              <span className="truncate text-nav">{r.label}</span>
              <span className="font-medium tabular-nums">{r.count}</span>
            </span>
            {/* Anchored at the left baseline; only the data end is rounded. */}
            <span className="h-2.5 rounded-r-[4px] bg-accent" style={{ width: `${(r.count / max) * 100}%` }} aria-hidden />
          </Link>
          {hover === r.formId && (
            <span role="tooltip" className="pointer-events-none absolute -top-7 right-1 z-10 rounded-control bg-ink px-2 py-1 text-xs whitespace-nowrap text-white shadow">
              {r.label}: {t('dash.tasksCount', { count: r.count })}
            </span>
          )}
        </li>
      ))}
    </ul>
  )
}

/** A compact share bar for the execution percentage, read together with the number beside it. */
function PercentCell({ value }: { value: number }) {
  return (
    <span className="flex items-center gap-2">
      <span className="h-1.5 w-16 overflow-hidden rounded-full bg-th-grey" aria-hidden>
        <span className="block h-full rounded-full bg-ok" style={{ width: `${Math.min(100, value)}%` }} />
      </span>
      <span className="tabular-nums">{value.toFixed(1)}</span>
    </span>
  )
}

function CountsHead({ first }: { first: string }) {
  const { t } = useTranslation()
  return (
    <thead>
      <tr>
        <th>{first}</th>
        <th>{t('svod.total')}</th>
        <th>{t('svod.done')}</th>
        <th>{t('svod.inProgress')}</th>
        <th>{t('svod.overdue')}</th>
        <th>{t('dash.percent')}</th>
      </tr>
    </thead>
  )
}

/** The figures of one row, each opening the list it counts. */
function CountsCells({ c, toList, scope }: { c: Counts; toList: (extra: string) => string; scope: string }) {
  const cell = (n: number, extra: string, tone?: string) => (
    <td className="text-right tabular-nums">
      {n > 0 ? (
        <Link to={toList(qs(scope, extra))} className={clsx('hover:underline', tone)}>
          {n}
        </Link>
      ) : (
        <span className="text-muted">0</span>
      )}
    </td>
  )
  return (
    <>
      {cell(c.total, '')}
      {cell(c.done, 'status=DONE', 'text-ok')}
      {cell(c.inProgress, 'status=IN_PROGRESS', 'text-accent')}
      {cell(c.overdue, 'status=OVERDUE', 'text-bad')}
      <td>
        <PercentCell value={c.percent} />
      </td>
    </>
  )
}

/** The structure, one level at a time: open a unit to see its sub-units and its own people. */
function ByUnit({ shared, toList }: { shared: string; toList: (extra: string) => string }) {
  const { t, i18n } = useTranslation()
  const [path, setPath] = useState<{ id: number; label: string }[]>([])
  const parent = path.at(-1)?.id ?? 0
  const data = useQuery({
    queryKey: ['dashboard', 'by-unit', shared, parent, i18n.language],
    queryFn: () => api.get<{ units: UnitRow[]; people: ExecutorRow[] }>(`/dashboard/by-unit?${qs(shared, `parentId=${parent}`)}`),
    placeholderData: keepPreviousData,
  })
  return (
    <Card title={t('dash.byUnit')}>
      <nav className="mb-2 flex flex-wrap items-center gap-1 text-sm" aria-label={t('dash.structure')}>
        <Button variant="link" onClick={() => setPath([])}>
          {t('dash.structure')}
        </Button>
        {path.map((p, i) => (
          <span key={p.id} className="flex items-center gap-1">
            <span className="text-muted">/</span>
            {i === path.length - 1 ? <span>{p.label}</span> : <Button variant="link" onClick={() => setPath(path.slice(0, i + 1))}>{p.label}</Button>}
          </span>
        ))}
      </nav>
      <QueryState loading={data.isLoading} error={data.error} empty={data.data?.units.length === 0 && data.data?.people.length === 0} />
      {!!data.data?.units.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <CountsHead first={t('dash.name')} />
            <tbody>
              {data.data.units.map((u) => (
                <tr key={u.unitId}>
                  <td>
                    {u.hasChildren ? (
                      <Button variant="link" className="text-left whitespace-normal" onClick={() => setPath([...path, { id: u.unitId, label: u.label }])}>
                        {u.label} ›
                      </Button>
                    ) : (
                      u.label
                    )}
                  </td>
                  <CountsCells c={u} toList={toList} scope={`unitId=${u.unitId}&responsible=true`} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {!!data.data?.people.length && (
        <div className="mt-4 overflow-x-auto">
          <p className="mb-2 text-sm text-muted">{t('dash.people')}</p>
          <table className="grid-table">
            <CountsHead first={t('task.field.employee')} />
            <tbody>
              {data.data.people.map((p) => (
                <tr key={p.employeeId}>
                  <td>{p.fullName}</td>
                  <CountsCells c={p} toList={toList} scope={`executorId=${p.employeeId}&responsible=true`} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  )
}

/** One of the three short lists (FR-040): nearest deadlines first, each opening its task. */
function DeadlineList({ title, group, shared, toList, tone }: { title: string; group: string; shared: string; toList: (extra: string) => string; tone: string }) {
  const { t, i18n } = useTranslation()
  const list = useQuery({
    queryKey: ['dashboard', 'list', group, shared, i18n.language],
    queryFn: () => api.page<TaskItem>(`/tasks?${qs(shared, `deadlineGroup=${group}&sort=dueDate&size=6`)}`),
  })
  return (
    <Card
      title={
        <span className="flex items-center gap-2">
          <span className={clsx('h-2.5 w-2.5 rounded-full', tone)} aria-hidden />
          {title}
          {!!list.data?.total && <span className="text-muted">· {list.data.total}</span>}
        </span>
      }
      actions={
        !!list.data?.total && (
          <Link to={toList(`deadlineGroup=${group}`)} className="text-sm text-accent hover:underline">
            {t('dash.all')}
          </Link>
        )
      }
    >
      <QueryState loading={list.isLoading} error={list.error} />
      {list.data?.items.length === 0 && <p className="text-muted">{t('dash.listEmpty')}</p>}
      <ul className="flex flex-col">
        {list.data?.items.map((task) => (
          <li key={task.id} className="border-b border-line last:border-0">
            <Link to={`/tasks/${task.id}`} className="flex flex-col gap-0.5 rounded-control px-1 py-2 hover:bg-chip">
              <span className="flex flex-wrap items-baseline justify-between gap-2">
                <span className="font-medium text-accent">{task.number}</span>
                <DueCell dueDate={task.dueDate} daysLeft={task.daysLeft} group={task.deadlineGroup} done={false} />
              </span>
              <span className="line-clamp-2 text-sm">{task.summary}</span>
              <span className="text-xs text-muted">{task.executors}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  )
}

export function DashboardPage() {
  const { t, i18n } = useTranslation()
  const me = useMe()
  const { shared } = useSharedFilters()
  const toList = (extra: string) => `/tasks?${qs(shared, extra)}`
  const overview = hasRole(me.data, 'GIVER', 'HEAD') // structure and executor breakdowns (FR-038, FR-039)

  const summary = useQuery({
    queryKey: ['dashboard', 'summary', shared],
    queryFn: () => api.get<Summary>(`/dashboard/summary?${shared}`),
    placeholderData: keepPreviousData,
  })
  const forms = useQuery({
    queryKey: ['dashboard', 'forms', shared, i18n.language],
    queryFn: () => api.get<FormCount[]>(`/dashboard/overdue-by-form?${shared}`),
    placeholderData: keepPreviousData,
  })
  const executors = useQuery({
    queryKey: ['dashboard', 'executors', shared, i18n.language],
    queryFn: () => api.get<ExecutorRow[]>(`/dashboard/by-executor?${qs(shared, 'size=10')}`),
    placeholderData: keepPreviousData,
    enabled: overview,
  })

  const s = summary.data
  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-xl font-semibold">{t('dash.title')}</h1>
      <SharedFilterBar />
      {!s ? (
        <QueryState loading={summary.isLoading} error={summary.error} onRetry={() => void summary.refetch()} />
      ) : (
        <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
          <Tile label={t('dash.total')} value={s.total} to={toList('')} />
          <Tile label={t('dash.done')} value={s.done} note={t('dash.doneNote', { percent: s.percent.toFixed(1), late: s.doneLate })} to={toList('status=DONE')} tone="ok" />
          <Tile label={t('dash.inProgress')} value={s.inProgress} to={toList('status=IN_PROGRESS')} tone="info" />
          <Tile label={t('dash.near')} value={s.near} to={toList('deadlineGroup=NEAR')} tone="warn" />
          <Tile label={t('dash.today')} value={s.today} to={toList('deadlineGroup=TODAY')} tone="warn" />
          <Tile label={t('dash.overdue')} value={s.overdue} to={toList('status=OVERDUE')} tone="bad" />
        </div>
      )}

      <div className="grid gap-4 lg:grid-cols-3">
        <DeadlineList title={t('dash.listNear')} group="NEAR" shared={shared} toList={toList} tone="bg-warn" />
        <DeadlineList title={t('dash.listToday')} group="TODAY" shared={shared} toList={toList} tone="bg-warn" />
        <DeadlineList title={t('dash.listOverdue')} group="OVERDUE" shared={shared} toList={toList} tone="bg-bad" />
      </div>

      <div className="grid gap-4 lg:grid-cols-3">
        <Card title={t('dash.overdueByForm')}>
          <QueryState loading={forms.isLoading} error={forms.error} />
          {forms.data && <OverdueByForm rows={forms.data} toList={toList} />}
        </Card>
        {overview && (
          <Card title={t('dash.byExecutor')} className="lg:col-span-2">
            <p className="-mt-2 mb-2 text-xs text-muted">{t('dash.top', { count: 10 })}</p>
            <QueryState loading={executors.isLoading} error={executors.error} empty={executors.data?.length === 0} />
            {!!executors.data?.length && (
              <div className="overflow-x-auto">
                <table className="grid-table">
                  <CountsHead first={t('task.field.employee')} />
                  <tbody>
                    {executors.data.map((e) => (
                      <tr key={e.employeeId}>
                        <td>
                          <Link to={toList(`executorId=${e.employeeId}&responsible=true`)} className="text-accent hover:underline">
                            {e.fullName}
                          </Link>
                          {e.unitName && <span className="block text-xs text-muted">{e.unitName}</span>}
                        </td>
                        <CountsCells c={e} toList={toList} scope={`executorId=${e.employeeId}&responsible=true`} />
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        )}
      </div>

      {overview && <ByUnit shared={shared} toList={toList} />}
    </div>
  )
}
