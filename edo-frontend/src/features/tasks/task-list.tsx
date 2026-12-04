import { keepPreviousData, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm, TaskItem } from '@/api/types'
import { DateInput, DateRange } from '@/components/date-input'
import { Icon } from '@/components/icons'
import { FilterSelect, Modal, PageHead, Pager, Pill, QueryState, formatDate, inputClass } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { StatTiles, type Summary, type TileFilter } from '@/features/dashboard/tiles'

import { type CustomFieldDef, customValueText, pick } from './custom-fields'
import { NewTaskForm } from './new-task'
import { StructureFilter } from './structure-filter'

const SIZES = [10, 20, 50, 100]
// new / draft open the new-task dialog; they are not filters.
const OWN_KEYS = ['new', 'draft', 'status', 'deadlineGroup', 'q', 'mine', 'needsReassign', 'awaitingReview', 'page', 'size', 'sort', 'docType', 'taskType', 'form', 'from', 'to']
const SORTS = ['dueDate', '-dueDate', '-sentAt', 'sentAt', 'number'] as const
// Keys that only shape the list itself, not which tasks are counted on the cards.
const NOT_FOR_CARDS = ['new', 'draft', 'page', 'size', 'sort', 'status', 'deadlineGroup']

type Set = (patch: Record<string, string | boolean>) => void

/** The task list. Filters live in the address, so a filtered view can be bookmarked or sent to a colleague. */
export function TaskListPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()

  const size = SIZES.includes(Number(params.get('size'))) ? Number(params.get('size')) : 10
  const filters = {
    status: params.get('status') ?? '',
    deadlineGroup: params.get('deadlineGroup') ?? '',
    q: params.get('q') ?? '',
    mine: params.get('mine') === 'true',
    needsReassign: params.get('needsReassign') === 'true',
    awaitingReview: params.get('awaitingReview') === 'true',
    page: Number(params.get('page') ?? 0),
  }
  const set: Set = (patch) => {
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
  apiParams.set('size', String(size))
  const list = useQuery({
    queryKey: ['tasks', apiParams.toString(), i18n.language],
    queryFn: () => api.page<TaskItem>('/tasks?' + apiParams.toString()),
    placeholderData: keepPreviousData,
  })
  // The cards count the same tasks as the list, before the status or deadline a card sets.
  const cardParams = new URLSearchParams(params)
  NOT_FOR_CARDS.forEach((k) => cardParams.delete(k))
  const summary = useQuery({
    queryKey: ['dashboard', 'summary', 'list', cardParams.toString()],
    queryFn: () => api.get<Summary>(`/dashboard/summary?${cardParams.toString()}`),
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
  // Until the field definitions arrive, a cf.* key cannot be told apart from an outside filter.
  const extra = !defs.isLoading && [...params.keys()].some((k) => !own.includes(k))
  const exportParams = new URLSearchParams(params)
  exportParams.delete('page')
  exportParams.delete('size')
  exportParams.delete('new')
  exportParams.delete('draft')
  exportParams.set('lang', i18n.language)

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

  const anyFilter = [...params.keys()].some((k) => !['new', 'draft', 'page', 'size'].includes(k))
  const resetAll = () => {
    const next = new URLSearchParams()
    if (params.get('size')) next.set('size', params.get('size')!)
    setParams(next, { replace: true })
  }
  const activeCard: TileFilter = { status: filters.status || undefined, deadlineGroup: filters.deadlineGroup || undefined }

  return (
    <div className="stack">
      <PageHead
        title={t('tasks.title')}
        sub={t('tasks.subtitle')}
        img="home"
        actions={
          isGiver && (
            <>
              <Link className="btn" to="/series">
                <Icon name="swap" />
                {t('nav.series')}
              </Link>
              <Link className="btn drf-tg" to="/drafts">
                <Icon name="draft" />
                {t('drafts.title')}
              </Link>
              <button type="button" className="btn primary nt-btn" onClick={openNew}>
                <Icon name="plus" />
                {t('nav.newTask')}
              </button>
            </>
          )
        }
      />
      {extra && (
        <p className="note chip flex flex-wrap items-center gap-3">
          {t('tasksExtra.extraFilter')}
          <button type="button" className="lnk" onClick={resetAll}>
            {t('tasksExtra.clear')}
          </button>
        </p>
      )}
      <FilterBar params={params} set={set} filters={filters} filterable={filterable} lang={lang} yesNo={yesNo} anyFilter={anyFilter} onReset={resetAll} />
      {summary.data && <StatTiles small summary={summary.data} active={activeCard} onPick={(f) => set({ status: f.status ?? '', deadlineGroup: f.deadlineGroup ?? '' })} />}

      <section className="card tcard tfg">
        <QueryState loading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} />
        {list.data && (
          <>
            <div className="ox">
              <table className="gt lt">
                <thead>
                  <tr>
                    <th className="c-no">№</th>
                    <ColumnHead className="g c-num" title={t('tasks.col.number')} on={!!params.get('docType')} onClear={() => set({ docType: '' })}>
                      <RefOptions refKey="docTypes" value={params.get('docType') ?? ''} onPick={(v) => set({ docType: v })} codes />
                    </ColumnHead>
                    <ColumnHead className="g c-txt" title={t('tasks.col.summary')} on={!!filters.q} onClear={() => set({ q: '' })}>
                      {(close) => (
                        <form
                          className="th-q"
                          onSubmit={(e) => {
                            e.preventDefault()
                            set({ q: (new FormData(e.currentTarget).get('q') as string).trim() })
                            close()
                          }}
                        >
                          <label className="srch">
                            <Icon name="search" />
                            <input name="q" placeholder={t('tasks.searchHint')} aria-label={t('app.search')} defaultValue={filters.q} autoFocus />
                          </label>
                          <button type="submit" className="btn primary">
                            {t('tasks.find')}
                          </button>
                        </form>
                      )}
                    </ColumnHead>
                    <ColumnHead className="g c-form" title={t('tasks.col.form')} on={!!params.get('form')} onClear={() => set({ form: '' })}>
                      <RefOptions refKey="taskForms" value={params.get('form') ?? ''} onPick={(v) => set({ form: v })} />
                    </ColumnHead>
                    <ColumnHead className="g c-cls" title={t('tasks.col.type')} on={!!params.get('taskType')} onClear={() => set({ taskType: '' })}>
                      <RefOptions refKey="taskTypes" value={params.get('taskType') ?? ''} onPick={(v) => set({ taskType: v })} label={t('task.taskType')} />
                    </ColumnHead>
                    <ColumnHead
                      className="b c-ex"
                      title={t('tasks.col.executors')}
                      on={seesStructure && !!(params.get('executorId') || params.get('org') || params.get('unitId'))}
                      onClear={seesStructure ? () => set({ executorId: '', org: '', unitId: '' }) : undefined}
                    >
                      {seesStructure && <StructureFilter params={params} set={set} />}
                    </ColumnHead>
                    <ColumnHead className="b c-due" title={t('tasks.col.due')} on={!!filters.deadlineGroup && filters.deadlineGroup !== 'REST'} onClear={() => set({ deadlineGroup: '' })}>
                      <Options
                        value={filters.deadlineGroup}
                        options={(['NEAR', 'TODAY', 'OVERDUE'] as const).map((g) => ({ value: g, label: t(`deadline.${g}`) }))}
                        onPick={(v) => set({ deadlineGroup: v })}
                      />
                    </ColumnHead>
                    <ColumnHead
                      className="b lt-st c-st"
                      title={t('tasks.col.status')}
                      on={!!filters.status || filters.mine || filters.needsReassign || filters.awaitingReview}
                      onClear={() => set({ status: '', mine: false, needsReassign: false, awaitingReview: false })}
                    >
                      <Options
                        value={filters.status}
                        options={(['IN_PROGRESS', 'OVERDUE', 'DONE'] as const).map((s) => ({ value: s, label: t(`status.${s}`) }))}
                        onPick={(v) => set({ status: v, deadlineGroup: filters.deadlineGroup === 'REST' ? '' : filters.deadlineGroup })}
                      />
                      <p className="th-sec">{t('tasks.f.also')}</p>
                      <div className="th-list">
                        <Toggle on={filters.mine} label={t('tasks.mine')} onToggle={(v) => set({ mine: v })} />
                        <Toggle on={filters.needsReassign} label={t('tasks.needsReassign')} onToggle={(v) => set({ needsReassign: v })} />
                        {isGiver && <Toggle on={filters.awaitingReview} label={t('tasks.awaitingReview')} onToggle={(v) => set({ awaitingReview: v })} />}
                      </div>
                    </ColumnHead>
                    {columns.map((d) => (
                      <th key={d.code} className="c-pr">
                        {pick(d.label, lang)}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {list.data.items.length === 0 && (
                    <tr>
                      <td colSpan={8 + columns.length} className="c muted py-7">
                        {t('tasks.noneForFilters')}
                      </td>
                    </tr>
                  )}
                  {list.data.items.map((task, i) => (
                    <tr
                      key={task.id}
                      className="click"
                      tabIndex={0}
                      onClick={() => void navigate(`/tasks/${task.id}`)}
                      onKeyDown={(e) => e.key === 'Enter' && void navigate(`/tasks/${task.id}`)}
                    >
                      {/* Running number across pages, so a row can be referred to ("the 12th task"). */}
                      <td className="num muted c">{filters.page * size + i + 1}</td>
                      <td className="t-acc c whitespace-nowrap">{task.number}</td>
                      <td className="lt-txt">
                        {task.summary}
                        {task.needsReassign && (
                          <>
                            {' '}
                            <Pill tone="warn">{t('tasks.needsReassign')}</Pill>
                          </>
                        )}
                        {task.awaitingReview > 0 && (
                          <>
                            {' '}
                            <Pill tone="info">{t('tasks.toReview', { count: task.awaitingReview })}</Pill>
                          </>
                        )}
                        {task.myRole && <span className="small muted mt-0.5 block">{t('tasks.myRole', { role: t(`exRole.${task.myRole}`) })}</span>}
                      </td>
                      <td className="c">{task.form}</td>
                      <td className="td-cls">
                        {task.docType} · {task.taskType}
                      </td>
                      <td>{task.executors}</td>
                      <Due task={task} />
                      <td className="c lt-st">
                        <Status task={task} />
                      </td>
                      {columns.map((d) => (
                        <td key={d.code}>{customValueText(d, task.custom?.[d.code], lang, yesNo)}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {list.data.total > 0 && (
              <Pager
                page={filters.page}
                size={size}
                total={list.data.total}
                onPage={(p) => set({ page: String(p) })}
                onSize={(n) => set({ size: n === 10 ? '' : String(n) })}
                lead={
                  // A page navigation, so the browser downloads the file with the session cookie.
                  <a className="btn pgr-xls" href={`/api/v1/reports/tasks.xlsx?${exportParams.toString()}`}>
                    <Icon name="excel" />
                    {t('tasksExtra.export')}
                  </a>
                }
              />
            )}
          </>
        )}
      </section>
      {newOpen && (
        <Modal large onClose={closeNew}>
          <NewTaskForm draftId={draftParam} onClose={closeNew} onDraftCreated={draftCreated} />
        </Modal>
      )}
    </div>
  )
}

/** The bar above the cards: due-date period, search, classification, sort and the
 *  installation's own filters. */
function FilterBar({
  params,
  set,
  filters,
  filterable,
  lang,
  yesNo,
  anyFilter,
  onReset,
}: {
  params: URLSearchParams
  set: Set
  filters: { q: string }
  filterable: CustomFieldDef[]
  lang: string
  yesNo: [string, string]
  anyFilter: boolean
  onReset: () => void
}) {
  const { t } = useTranslation()
  const form = useTaskForm()
  const select = (key: string, label: string, icon: 'file' | 'type' | 'form', items?: { id: number; label: string }[]) => (
    <FilterSelect label={label} icon={icon} value={params.get(key) ?? ''} onChange={(v) => set({ [key]: v })} options={items?.map((i) => ({ value: i.id, label: i.label }))} />
  )
  return (
    <div className="fbar" role="search">
      <div className="frow">
        <DateRange label={t('tasks.dueRange')} from={params.get('from') ?? ''} to={params.get('to') ?? ''} onChange={(from, to) => set({ from, to })} />
        <span className="fsep" aria-hidden="true" />
        <label className="srch fq-m">
          <Icon name="search" />
          <input
            key={filters.q}
            placeholder={t('tasks.searchHint')}
            aria-label={t('app.search')}
            defaultValue={filters.q}
            onKeyDown={(e) => e.key === 'Enter' && set({ q: e.currentTarget.value })}
            onBlur={(e) => e.target.value !== filters.q && set({ q: e.target.value })}
          />
        </label>
        {select('docType', t('task.docType'), 'file', form.data?.docTypes)}
        {select('taskType', t('task.taskType'), 'type', form.data?.taskTypes)}
        {select('form', t('task.form'), 'form', form.data?.taskForms)}
        <FilterSelect
          label={t('tasks.f.sort')}
          icon="sort"
          all={false}
          value={params.get('sort') ?? ''}
          onChange={(v) => set({ sort: v })}
          options={SORTS.map((s) => ({ value: s === 'dueDate' ? '' : s, label: t(`tasks.f.sorts.${s}`) }))}
        />
        {filterable.map((d) => (
          <CustomFilter key={d.code} def={d} lang={lang} yesNo={yesNo} value={params.get(`cf.${d.code}`) ?? ''} onChange={(v) => set({ [`cf.${d.code}`]: v })} />
        ))}
        {anyFilter && (
          <button type="button" className="freset fr-ic" data-tip aria-label={t('dash.reset')} title={t('dash.reset')} onClick={onReset}>
            <Icon name="reset" />
          </button>
        )}
      </div>
    </div>
  )
}

function useTaskForm() {
  const { i18n } = useTranslation()
  return useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm>('/task-form') })
}

/** The deadline: the date and what is left; the cell turns red when late, yellow when close. */
function Due({ task }: { task: TaskItem }) {
  const { t } = useTranslation()
  if (!task.dueDate)
    return (
      <td className="c">
        <span className="muted">{t('deadline.none')}</span>
      </td>
    )
  const done = task.status === 'DONE'
  const d = task.daysLeft
  let note = ''
  let tone = 'muted'
  if (!done && d !== null) {
    if (d < 0) {
      note = t('deadline.late', { count: -d })
      tone = 't-bad'
    } else if (d === 0) {
      note = t('deadline.today')
      tone = 't-warn'
    } else {
      note = t('deadline.left', { count: d })
      if (d <= 3) tone = 't-warn'
    }
  }
  const cell = done || d === null ? '' : d < 0 ? 'tf-over' : d <= 3 ? 'tf-soon' : ''
  return (
    <td className={clsx('c', cell)}>
      <span className="due">
        <span>{formatDate(task.dueDate)}</span>
        {note && <span className={clsx('small', tone)}>{note}</span>}
      </span>
    </td>
  )
}

function Status({ task }: { task: TaskItem }) {
  const { t } = useTranslation()
  const late = task.status === 'DONE' && task.completedLate
  const tone = late ? 'late' : task.status === 'DONE' ? 'ok' : task.status === 'OVERDUE' ? 'bad' : 'ip'
  return (
    <span className={`st st-${tone}`}>
      {t(`status.${task.status}`)}
      {late && ` (${t('status.late')})`}
    </span>
  )
}

/** A column heading with a funnel: it opens the column's filters under it; the funnel is blue
 *  while one of them is set. Children may be a function that receives `close`. */
function ColumnHead({
  title,
  className,
  on,
  onClear,
  children,
}: {
  title: string
  className: string
  on: boolean
  onClear?: () => void
  children: ReactNode | ((close: () => void) => ReactNode)
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  const pop = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)
  const close = () => setOpen(false)
  const hasBody = typeof children === 'function' || !!children

  // Fixed under the funnel, so the table's own scrolling does not cut it off.
  useLayoutEffect(() => {
    if (!open) return
    const place = () => {
      const b = button.current?.getBoundingClientRect()
      const p = pop.current
      if (!b || !p) return
      setPos({
        top: Math.min(b.bottom + 6, window.innerHeight - p.offsetHeight - 8),
        left: Math.max(8, Math.min(b.right - p.offsetWidth, window.innerWidth - p.offsetWidth - 8)),
      })
    }
    place()
    window.addEventListener('scroll', place, true)
    window.addEventListener('resize', place)
    return () => {
      window.removeEventListener('scroll', place, true)
      window.removeEventListener('resize', place)
    }
  }, [open])
  useEffect(() => {
    if (!open) return
    const down = (e: MouseEvent) => {
      const target = e.target as Node
      if (!pop.current?.contains(target) && !button.current?.contains(target)) setOpen(false)
    }
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', down)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('mousedown', down)
      document.removeEventListener('keydown', esc)
    }
  }, [open])

  return (
    <th className={className}>
      <span className="th-in">
        <span className="th-l">{title}</span>
        {hasBody && (
          <button
            ref={button}
            type="button"
            className={clsx('th-f', on && 'on', open && 'open')}
            aria-label={`${t('tasks.f.filter')}: ${title}`}
            title={`${t('tasks.f.filter')}: ${title}`}
            aria-expanded={open}
            onClick={(e) => {
              e.stopPropagation()
              setOpen(!open)
            }}
          >
            <Icon name="filter" />
          </button>
        )}
      </span>
      {open &&
        createPortal(
          <div ref={pop} className="th-pop" role="dialog" aria-label={`${t('tasks.f.filter')}: ${title}`} style={pos ? { top: pos.top, left: pos.left } : { visibility: 'hidden' }}>
            <div className="th-pop-h">
              <b>{title}</b>
              {on && onClear && (
                <button
                  type="button"
                  className="lnk"
                  onClick={() => {
                    onClear()
                    close()
                  }}
                >
                  {t('tasksExtra.clear')}
                </button>
              )}
            </div>
            <div className="th-pop-b" onClick={(e) => (e.target as HTMLElement).closest('.th-opt') && close()}>
              {typeof children === 'function' ? children(close) : children}
            </div>
          </div>,
          document.body,
        )}
    </th>
  )
}

function Check() {
  return (
    <svg className="ic th-ok" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <path d="M10 15.172l9.192-9.193 1.415 1.414L10 18l-6.364-6.364 1.414-1.414z" />
    </svg>
  )
}

/** The choices of a column filter, listed at once: one click sets one. */
function Options({
  value,
  options,
  onPick,
  label,
}: {
  value: string
  options: { value: string | number; label: string; code?: string }[]
  onPick: (v: string) => void
  label?: string
}) {
  const { t } = useTranslation()
  return (
    <>
      {label && <p className="th-sec">{label}</p>}
      <div className="th-list" role="listbox" aria-label={label ?? t('tasks.f.filter')}>
        {[{ value: '', label: t('app.all') }, ...options].map((o) => (
          <button key={o.value} type="button" role="option" className="th-opt" aria-selected={String(value) === String(o.value)} onClick={() => onPick(String(o.value))}>
            <span>
              {'code' in o && o.code && <b className="th-code">{o.code}</b>}
              {o.label}
            </span>
            <Check />
          </button>
        ))}
      </div>
    </>
  )
}

function RefOptions({ refKey, value, onPick, label, codes }: { refKey: 'docTypes' | 'taskTypes' | 'taskForms'; value: string; onPick: (v: string) => void; label?: string; codes?: boolean }) {
  const form = useTaskForm()
  const items = (form.data?.[refKey] ?? []) as { id: number; label: string; code?: string }[]
  return <Options label={label} value={value} onPick={onPick} options={items.map((i) => ({ value: i.id, label: i.label, code: codes ? i.code : undefined }))} />
}

function Toggle({ on, label, onToggle }: { on: boolean; label: string; onToggle: (on: boolean) => void }) {
  return (
    <button type="button" role="option" className="th-opt" aria-selected={on} onClick={() => onToggle(!on)}>
      <span>{label}</span>
      <Check />
    </button>
  )
}

/** One filter for a custom field: a choice for select and yes/no fields, an exact value otherwise. */
function CustomFilter({ def, lang, yesNo, value, onChange }: { def: CustomFieldDef; lang: string; yesNo: [string, string]; value: string; onChange: (v: string) => void }) {
  const label = pick(def.label, lang)
  if (def.type === 'SELECT' || def.type === 'MULTI_SELECT' || def.type === 'BOOLEAN') {
    const options = def.type === 'BOOLEAN' ? [{ code: 'true', name: yesNo[0] }, { code: 'false', name: yesNo[1] }] : def.options.map((o) => ({ code: o.code, name: pick(o.label, lang) }))
    return <FilterSelect label={label} icon="flag" value={value} onChange={onChange} options={options.map((o) => ({ value: o.code, label: o.name }))} />
  }
  if (def.type === 'DATE') return <DateInput className="date" aria-label={label} placeholder={label} value={value} onChange={onChange} />
  return (
    <label className="srch max-w-56">
      <Icon name="filter" />
      <input
        key={value}
        type={def.type === 'NUMBER' ? 'number' : 'text'}
        className={inputClass}
        placeholder={label}
        aria-label={label}
        defaultValue={value}
        onKeyDown={(e) => e.key === 'Enter' && onChange(e.currentTarget.value)}
        onBlur={(e) => e.target.value !== value && onChange(e.target.value)}
      />
    </label>
  )
}

