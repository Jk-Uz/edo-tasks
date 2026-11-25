import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm, TaskItem } from '@/api/types'
import { Button, Card, FilterSelect, Modal, Pager, Pill, QueryState, inputClass } from '@/components/ui'
import { DateInput } from '@/components/date-input'
import { hasRole, useMe } from '@/features/auth/auth'

import { type CustomFieldDef, customValueText, pick } from './custom-fields'
import { StructureFilter } from './structure-filter'
import { NewTaskForm } from './new-task'
import { DueCell, StatusPill } from './shared'

const SIZE = 10
// The filters behind "More filters" (FR-054); the panel starts open when one of them is set.
const MORE_KEYS = ['docType', 'taskType', 'form', 'from', 'to', 'sort', 'executorId', 'org', 'unitId']
// new / draft open the new-task dialog; they are not filters.
const OWN_KEYS = ['new', 'draft', 'status', 'deadlineGroup', 'q', 'mine', 'needsReassign', 'awaitingReview', 'page', 'sort', 'docType', 'taskType', 'form', 'from', 'to']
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
    awaitingReview: params.get('awaitingReview') === 'true',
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
  apiParams.delete('new')
  apiParams.delete('draft')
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
  const isGiver = hasRole(me.data, 'GIVER')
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
  exportParams.delete('new')
  exportParams.delete('draft')

  // The new-task dialog lives in the address (?new=1, or ?draft=ID for a draft), so Back closes it
  // and a draft can be opened from the drafts list.
  const draftParam = Number(params.get('draft')) || null
  const newOpen = isGiver && (params.get('new') === '1' || draftParam !== null)
  const openNew = () => {
    const next = new URLSearchParams(params)
    next.set('new', '1')
    setParams(next)
  }
  const closeNew = () => {
    const next = new URLSearchParams(params)
    next.delete('new')
    next.delete('draft')
    setParams(next, { replace: true })
  }
  const draftCreated = (id: number) => {
    const next = new URLSearchParams(params)
    next.delete('new')
    next.set('draft', String(id))
    setParams(next, { replace: true })
  }
  exportParams.set('lang', i18n.language)

  return (
    <Card
      title={t('tasks.title')}
      actions={
        <>
          {isGiver && (
            <Button variant="primary" onClick={openNew}>
              + {t('nav.newTask')}
            </Button>
          )}
          {/* A page navigation, so the browser downloads the file with the session cookie. */}
          <a href={`/api/v1/reports/tasks.xlsx?${exportParams.toString()}`} className="inline-flex h-8 items-center rounded-control border border-line bg-white px-3 text-sm hover:border-primary hover:text-primary">
            {t('tasksExtra.export')}
          </a>
        </>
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
        <FilterSelect
          label={t('tasks.col.status')}
          value={filters.status}
          onChange={(v) => set({ status: v })}
          options={(['IN_PROGRESS', 'OVERDUE', 'DONE'] as const).map((s) => ({ value: s, label: t(`status.${s}`) }))}
        />
        <FilterSelect
          label={t('tasks.col.due')}
          value={filters.deadlineGroup}
          onChange={(v) => set({ deadlineGroup: v })}
          options={(['NEAR', 'TODAY', 'OVERDUE'] as const).map((g) => ({ value: g, label: t(`deadline.${g}`) }))}
        />
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={filters.mine} onChange={(e) => set({ mine: e.target.checked })} />
          {t('tasks.mine')}
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={filters.needsReassign} onChange={(e) => set({ needsReassign: e.target.checked })} />
          {t('tasks.needsReassign')}
        </label>
        {isGiver && (
          <label className="flex items-center gap-1.5">
            <input type="checkbox" checked={filters.awaitingReview} onChange={(e) => set({ awaitingReview: e.target.checked })} />
            {t('tasks.awaitingReview')}
          </label>
        )}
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
                  <th className="w-10">№</th>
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
                {list.data.items.map((task, i) => (
                  <tr
                    key={task.id}
                    className="clickable"
                    tabIndex={0}
                    onClick={() => void navigate(`/tasks/${task.id}`)}
                    onKeyDown={(e) => e.key === 'Enter' && void navigate(`/tasks/${task.id}`)}
                  >
                    {/* Running number across pages, so a row can be referred to ("the 12th task"). */}
                    <td className="text-right text-muted tabular-nums">{filters.page * SIZE + i + 1}</td>
                    <td className="font-medium whitespace-nowrap text-accent">{task.number}</td>
                    <td className="min-w-64">
                      {task.summary}
                      {task.needsReassign && (
                        <span className="ml-2">
                          <Pill tone="warn">{t('tasks.needsReassign')}</Pill>
                        </span>
                      )}
                      {task.awaitingReview > 0 && (
                        <span className="ml-2">
                          <Pill tone="info">{t('tasks.toReview', { count: task.awaitingReview })}</Pill>
                        </span>
                      )}
                      {task.myRole && <span className="mt-0.5 block text-xs text-muted">{t('tasks.myRole', { role: t(`exRole.${task.myRole}`) })}</span>}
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
      {newOpen && (
        <Modal large onClose={closeNew}>
          <NewTaskForm draftId={draftParam} onClose={closeNew} onDraftCreated={draftCreated} />
        </Modal>
      )}
    </Card>
  )
}

/** Classification, due-date range, sort and — for those who see the structure — executor and unit (FR-054). */
function MoreFilters({ params, set, seesStructure }: { params: URLSearchParams; set: (patch: Record<string, string>) => void; seesStructure: boolean }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const form = useQuery({ queryKey: ['task-form', lang], queryFn: () => api.get<TaskForm>('/task-form') })

  const select = (key: string, label: string, items: { value: string | number; label: string }[] | undefined, all = true) => (
    <FilterSelect label={label} value={params.get(key) ?? ''} onChange={(v) => set({ [key]: v })} options={items} all={all} />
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
          <DateInput className="w-36" aria-label={`${t('tasks.col.due')} ${t('dash.from')}`} value={params.get('from') ?? ''} onChange={(value) => set({ from: value })} />
          <span className="text-muted">—</span>
          <DateInput className="w-36" aria-label={`${t('tasks.col.due')} ${t('dash.to')}`} value={params.get('to') ?? ''} onChange={(value) => set({ to: value })} />
        </span>
        {select('sort', t('tasks.f.sort'), SORTS.map((s) => ({ value: s === 'dueDate' ? '' : s, label: t(`tasks.f.sorts.${s}`) })), false)}
      </div>
      {seesStructure && <StructureFilter params={params} set={set} />}
    </div>
  )
}

/** One filter for a custom field: a choice for select and yes/no fields, an exact value otherwise. */
function CustomFilter({ def, lang, yesNo, all, value, onChange }: { def: CustomFieldDef; lang: string; yesNo: [string, string]; all: string; value: string; onChange: (v: string) => void }) {
  const label = pick(def.label, lang)
  if (def.type === 'SELECT' || def.type === 'MULTI_SELECT' || def.type === 'BOOLEAN') {
    const options = def.type === 'BOOLEAN' ? [{ code: 'true', name: yesNo[0] }, { code: 'false', name: yesNo[1] }] : def.options.map((o) => ({ code: o.code, name: pick(o.label, lang) }))
    return <FilterSelect label={label} value={value} onChange={onChange} options={options.map((o) => ({ value: o.code, label: o.name }))} />
  }
  if (def.type === 'DATE') {
    return (
      <span className="flex items-center gap-1.5 text-sm">
        <span className="whitespace-nowrap text-muted">{label}</span>
        <DateInput className="w-40" aria-label={label} value={value} onChange={onChange} />
      </span>
    )
  }
  return (
    <label className="flex items-center gap-1.5 text-sm">
      <span className="whitespace-nowrap text-muted">{label}</span>
      <input
        key={value}
        type={def.type === 'NUMBER' ? 'number' : 'text'}
        className={inputClass + ' max-w-48'}
        placeholder={all}
        defaultValue={value}
        onKeyDown={(e) => e.key === 'Enter' && onChange(e.currentTarget.value)}
        onBlur={(e) => e.target.value !== value && onChange(e.target.value)}
      />
    </label>
  )
}
