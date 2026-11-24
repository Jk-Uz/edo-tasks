import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskItem } from '@/api/types'
import { Card, Pager, Pill, QueryState, inputClass } from '@/components/ui'

import { type CustomFieldDef, customValueText, pick } from './custom-fields'
import { DueCell, StatusPill } from './shared'

const SIZE = 20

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

  const own = ['status', 'deadlineGroup', 'q', 'mine', 'needsReassign', 'page', 'sort', ...filterable.map((d) => `cf.${d.code}`)]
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
      </div>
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
