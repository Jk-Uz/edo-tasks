import { keepPreviousData, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api } from '@/api/client'
import { Icon } from '@/components/icons'
import { Pager, QueryState } from '@/components/ui'
import { ExecutorFilter } from '@/features/tasks/structure-filter'

import { qs, useSharedFilters } from './filters'

/** Counts of task × responsible-executor pairs (main and equal executors), so that the rows
 *  of the table add up to its «Всего» row. */
type Cells = {
  total: number
  done: number
  inProgress: number
  today: number
  near: number
  overdue: number
  byDocType: Record<string, number>
  byForm: Record<string, number>
}
type Column = { id: number; code: string; label: string }
type Person = { id: number; fullName: string }
type Row = { kind: 'direct' | 'unit'; unitId: number; label?: string; people: Person[]; external?: boolean; cells: Cells }
type Group = { unitId: number; label: string; headName: string | null; cells: Cells; rows: Row[] }
type ExecutorItem = { employeeId: number; fullName: string; unitName: string | null; external: boolean; cells: Cells }
type Overview = {
  columns: { docTypes: Column[]; forms: Column[] }
  total: Cells
  groups: Group[]
  executors: { items: ExecutorItem[]; total: number } | null
}

const EX_ROWS = 10

/** The table shows everyone in the organisation, also with no tasks, so it is empty only without rows. */
function hasRows(d: Overview) {
  return d.groups.length > 0 || (d.executors?.total ?? 0) > 0
}

/** «Масъул ижрочилар» → «Ш.Абдуллаев»; the full name stays in the tooltip. */
function shortName(n: string) {
  const [fam, name] = n.split(' ')
  return name ? `${name[0]}.${fam}` : (fam ?? n)
}

function People({ people }: { people: Person[] }) {
  const short = people.map((p) => shortName(p.fullName))
  return (
    <div className="people">
      {people.map((p, i) => (
        <span key={p.id} className="person" title={p.fullName}>
          <Icon name="user" />
          {/* Two people with the same short form get their full names. */}
          <span>{short.indexOf(short[i]!) !== short.lastIndexOf(short[i]!) ? p.fullName : short[i]}</span>
        </span>
      ))}
    </div>
  )
}

/** A short header for a document type: its code when it is an abbreviation (РТ, ИФ). */
const docHead = (c: Column) => (c.code && c.code.length <= 4 ? c.code : c.label)

/** «Общие показатели»: responsible executors grouped by the deputy chairmen's verticals, with
 *  units and subordinate organisations inside, or one row per executor. Every number opens the
 *  task list with the same filters plus its row and column. */
export function OverviewCard() {
  const { t, i18n } = useTranslation()
  const { params, shared, setMany } = useSharedFilters()
  const [view, setView] = useState<'units' | 'executors'>('units')
  const [page, setPage] = useState(0)
  const [shut, setShut] = useState<Set<number>>(new Set())

  const data = useQuery({
    queryKey: ['dashboard', 'overview', shared, view, page, i18n.language],
    queryFn: () => api.get<Overview>(`/dashboard/overview?${qs(shared, `view=${view}`, view === 'executors' ? `page=${page}&size=${EX_ROWS}` : '')}`),
    placeholderData: keepPreviousData,
  })
  const d = data.data
  const toList = (...extra: string[]) => `/tasks?${qs(shared, ...extra)}`

  const cols = d
    ? [
        { k: 'all', v: (c: Cells) => c.total, f: '' },
        { k: 'ok', v: (c: Cells) => c.done, f: 'status=DONE' },
        { k: 'ip', v: (c: Cells) => c.inProgress, f: 'status=IN_PROGRESS' },
        { k: 'today', v: (c: Cells) => c.today, f: 'deadlineGroup=TODAY' },
        { k: 'near', v: (c: Cells) => c.near, f: 'deadlineGroup=NEAR' },
        { k: 'od', v: (c: Cells) => c.overdue, f: 'status=OVERDUE' },
        ...d.columns.docTypes.map((x) => ({ k: 'doc', v: (c: Cells) => c.byDocType[x.id] ?? 0, f: `docType=${x.id}` })),
        ...d.columns.forms.map((x) => ({ k: 'form', v: (c: Cells) => c.byForm[x.id] ?? 0, f: `form=${x.id}` })),
      ]
    : []
  const cells = (c: Cells, scope: string) =>
    cols.map((col, i) => {
      const v = col.v(c)
      return (
        <td key={i} className={clsx('ov-v', `ov-${col.k}`, !v && 'zero')}>
          {v ? <Link to={toList(scope, col.f)}>{v}</Link> : '0'}
        </td>
      )
    })
  const row = (no: number, name: ReactNode, external: boolean | undefined, c: Cells, scope: string, key: string) => (
    <tr key={key} className="ov-row">
      <td className="ov-no">{no}</td>
      <td className={clsx('ov-name', external && 'ext')}>{name}</td>
      {cells(c, scope)}
    </tr>
  )
  // A row of one person narrows to that person; a row of a unit, to the unit and all below it.
  const rowScope = (r: Row) => (r.kind === 'direct' && r.people.length === 1 ? `executorId=${r.people[0]!.id}&responsible=true` : `unitId=${r.unitId}&responsible=true`)

  let body: ReactNode = null
  let foot: ReactNode = null
  if (d && view === 'units') {
    let no = 0
    body = d.groups.map((g) => {
      const closed = shut.has(g.unitId)
      return [
        <tr key={`g${g.unitId}`} className="ov-group">
          <td colSpan={2}>
            <button
              type="button"
              className="ov-tg"
              aria-expanded={!closed}
              onClick={() => {
                const next = new Set(shut)
                if (!next.delete(g.unitId)) next.add(g.unitId)
                setShut(next)
              }}
            >
              <Icon name="down" />
              <span className="ov-gn">
                <span>{g.label}</span>
                {g.headName && <span> - {shortName(g.headName)}</span>}
              </span>
              <b>{g.rows.length}</b>
            </button>
          </td>
          {cells(g.cells, `unitId=${g.unitId}&responsible=true`)}
        </tr>,
        ...g.rows.map((r) => {
          no++
          if (closed) return null
          const label = r.kind === 'direct' ? t('dash.ov.direct') : r.label
          return row(
            no,
            <>
              <Link className="ov-t" to={toList(rowScope(r))}>
                {label}
              </Link>
              <People people={r.people} />
            </>,
            r.external,
            r.cells,
            rowScope(r),
            `r${g.unitId}-${r.kind}-${r.unitId}`,
          )
        }),
      ]
    })
  } else if (d?.executors) {
    body = d.executors.items.map((e, i) =>
      row(
        page * EX_ROWS + i + 1,
        <>
          <Link className="ov-t" to={toList(`executorId=${e.employeeId}&responsible=true`)}>
            {e.fullName}
          </Link>
          {e.unitName && <span className="ov-sub">{e.unitName}</span>}
        </>,
        e.external,
        e.cells,
        `executorId=${e.employeeId}&responsible=true`,
        `e${e.employeeId}`,
      ),
    )
    foot = <Pager page={page} size={EX_ROWS} total={d.executors.total} onPage={setPage} />
  }

  const forms = d?.columns.forms ?? []
  const docs = d?.columns.docTypes ?? []
  const views = [
    ['units', t('dash.ov.viewTotal')],
    ['executors', t('dash.ov.viewExecutor')],
  ] as const
  return (
    <section className="card tcard tfg ov-card">
      <div className="hd">
        <h2>{view === 'units' ? t('dash.ov.title') : t('dash.byExecutor')}</h2>
        <div className="acts">
          <ExecutorFilter params={params} set={setMany} />
          <div role="radiogroup" aria-label={t('dash.ov.view')} className="seg">
            {views.map(([k, l]) => (
              <button
                key={k}
                type="button"
                role="radio"
                aria-checked={view === k}
                onClick={() => {
                  setView(k)
                  setPage(0)
                }}
              >
                {l}
              </button>
            ))}
          </div>
        </div>
      </div>
      <QueryState loading={data.isLoading} error={data.error} onRetry={() => void data.refetch()} />
      {d && !hasRows(d) && <p className="muted">{t('app.empty')}</p>}
      {d && hasRows(d) && (
        <>
          <div className="ox">
            <table className="ov">
              <colgroup>
                <col className="c-no" />
                <col />
                {[0, 1, 2, 3, 4].map((i) => (
                  <col key={i} className="c-n" />
                ))}
                <col className="c-od" />
                {docs.map((x) => (
                  <col key={x.id} className="c-doc" />
                ))}
                {forms.map((x) => (
                  <col key={x.id} className="c-n" />
                ))}
              </colgroup>
              <thead>
                <tr>
                  <th rowSpan={2}>{t('dash.ov.no')}</th>
                  <th rowSpan={2} className="ov-name">
                    {t('dash.ov.executors')}
                  </th>
                  <th rowSpan={2}>{t('dash.ov.total')}</th>
                  <th rowSpan={2}>{t('dash.ov.done')}</th>
                  <th rowSpan={2}>{t('dash.ov.inProgress')}</th>
                  <th colSpan={2} className="ov-sp">
                    {t('dash.ov.ofWhich')}
                  </th>
                  <th rowSpan={2}>{t('dash.ov.overdue')}</th>
                  {docs.length > 0 && (
                    <th colSpan={docs.length} className="ov-sp">
                      {t('dash.ov.ofWhich')}
                    </th>
                  )}
                  {forms.length > 0 && (
                    <th colSpan={forms.length} className="ov-sp">
                      {t('dash.ov.including')}
                    </th>
                  )}
                </tr>
                <tr>
                  <th>{t('dash.ov.today')}</th>
                  <th>{t('dash.ov.near')}</th>
                  {docs.map((x) => (
                    <th key={x.id} title={x.label}>
                      {docHead(x)}
                    </th>
                  ))}
                  {forms.map((x) => (
                    <th key={x.id}>{x.label}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                <tr className="ov-sum">
                  <td colSpan={2}>{t('dash.ov.sum')}</td>
                  {cells(d.total, '')}
                </tr>
                {body}
              </tbody>
            </table>
          </div>
          {foot}
        </>
      )}
    </section>
  )
}
