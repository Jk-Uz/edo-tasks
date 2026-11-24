import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskItem } from '@/api/types'
import { Card, Pager, Pill, QueryState, inputClass } from '@/components/ui'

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
  const own = ['status', 'deadlineGroup', 'q', 'mine', 'needsReassign', 'page', 'sort']
  const extra = [...params.keys()].some((k) => !own.includes(k))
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
