import { keepPreviousData, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Icon } from '@/components/icons'
import { FilterSelect, PageHead, QueryState } from '@/components/ui'

import { SharedFilterBar, qs, useSharedFilters } from './filters'

const GROUPS = ['unit', 'executor', 'organization', 'docType', 'taskType', 'form', 'status', 'month'] as const
// The two cuts the prototype offers as tabs; the others stay one choice away.
const TABS = ['organization', 'executor'] as const

type Counts = { total: number; done: number; doneLate: number; inProgress: number; overdue: number; percent: number }
type Svod = { groupNames: string[]; rows: (Counts & { keys: string[]; subtotal: boolean })[]; total: Counts; filters: string }

/** The svod for the Chairman (BR-062): grouped counts on screen, and the same as an A4-ready Excel file. */
export function SvodPage() {
  const { t, i18n } = useTranslation()
  const { params, shared, set, setMany } = useSharedFilters()
  const g1 = params.get('g1') ?? 'organization'
  const g2 = params.get('g2') ?? ''
  const status = params.get('status') ?? ''
  const query = qs(shared, status && `status=${status}`, `groupBy=${[g1, g2].filter(Boolean).join(',')}`)

  const svod = useQuery({
    queryKey: ['svod', query, i18n.language],
    queryFn: () => api.get<Svod>(`/reports/svod?${query}`),
    placeholderData: keepPreviousData,
  })
  const d = svod.data
  const names = d?.groupNames.length ?? 1

  const num = (k: string, v: number, text: string | number = v) => <td className={clsx('ov-v', `ov-${k}`, !v && 'zero')}>{text}</td>
  const cells = (c: Counts) => (
    <>
      {num('all', c.total)}
      {num('ok', c.done)}
      {num('today', c.doneLate)}
      {num('ip', c.inProgress)}
      {num('od', c.overdue)}
      {num('all', c.percent, c.percent.toFixed(1))}
    </>
  )
  const others = GROUPS.filter((g) => !(TABS as readonly string[]).includes(g))

  return (
    <div className="stack">
      <PageHead title={t('nav.svod')} sub={d ? `${t('svod.subtitle')} · ${d.filters}` : t('svod.subtitle')} img="list" />
      <hr className="ph-hr" />
      <SharedFilterBar
        extra={
          <FilterSelect
            label={t('tasks.col.status')}
            icon="status"
            value={status}
            onChange={(v) => set('status', v)}
            options={(['IN_PROGRESS', 'OVERDUE', 'DONE'] as const).map((s) => ({ value: s, label: t(`status.${s}`) }))}
          />
        }
      />
      <section className="card tcard tfg ov-card rp-card">
        <div className="hd">
          <h2>{t('dash.ov.title')}</h2>
          <div className="acts">
            <div role="radiogroup" aria-label={t('svod.group1')} className="seg">
              {TABS.map((g) => (
                <button key={g} type="button" role="radio" aria-checked={g1 === g} onClick={() => setMany({ g1: g, g2: g2 === g ? '' : g2 })}>
                  {t(`svod.tab.${g}`)}
                </button>
              ))}
            </div>
            <FilterSelect
              label={t('svod.moreCuts')}
              icon="unit"
              value={(TABS as readonly string[]).includes(g1) ? '' : g1}
              onChange={(v) => setMany({ g1: v || 'organization', g2: g2 === v ? '' : g2 })}
              options={others.map((g) => ({ value: g, label: t(`svod.group.${g}`) }))}
            />
            <FilterSelect
              label={t('svod.group2')}
              icon="grid4"
              value={g2}
              onChange={(v) => set('g2', v)}
              options={GROUPS.filter((g) => g !== g1).map((g) => ({ value: g, label: t(`svod.group.${g}`) }))}
            />
          </div>
        </div>
        <QueryState loading={svod.isLoading} error={svod.error} onRetry={() => void svod.refetch()} />
        {d && (
          <>
            <div className={clsx('ox', svod.isFetching && 'opacity-60')}>
              <table className="ov rpt">
                <colgroup>
                  <col className="c-no" />
                  {d.groupNames.map((g) => (
                    <col key={g} className="c-name" />
                  ))}
                  {[0, 1, 2, 3, 4, 5].map((i) => (
                    <col key={i} className="c-val" />
                  ))}
                </colgroup>
                <thead>
                  <tr>
                    <th rowSpan={2}>{t('dash.ov.no')}</th>
                    {d.groupNames.map((g) => (
                      <th key={g} rowSpan={2} className="ov-name">
                        {g}
                      </th>
                    ))}
                    <th rowSpan={2}>{t('dash.total')}</th>
                    <th colSpan={5} className="ov-sp">
                      {t('svod.ofThem')}
                    </th>
                  </tr>
                  <tr>
                    <th>{t('svod.done')}</th>
                    <th>{t('svod.late')}</th>
                    <th>{t('svod.inProgress')}</th>
                    <th>{t('svod.overdue')}</th>
                    <th>{t('svod.percent')}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr className="ov-sum">
                    <td colSpan={names + 1}>{t('svod.grand')}</td>
                    {cells(d.total)}
                  </tr>
                  {(() => {
                    let no = 0
                    return d.rows.map((r, i) =>
                      r.subtotal ? (
                        <tr key={i} className="ov-group">
                          <td colSpan={names + 1}>
                            {r.keys[0]} — {t('svod.subtotal')}
                          </td>
                          {cells(r)}
                        </tr>
                      ) : (
                        <tr key={i} className="ov-row">
                          <td className="ov-no">{++no}</td>
                          {r.keys.map((k, j) => (
                            <td key={j} className="ov-name">
                              {k}
                            </td>
                          ))}
                          {cells(r)}
                        </tr>
                      ),
                    )
                  })()}
                </tbody>
              </table>
            </div>
            <div className="rp-foot">
              {/* A page navigation: the browser downloads the file with the session cookie. */}
              <a className="btn primary" href={`/api/v1/reports/svod.xlsx?${qs(query, `lang=${i18n.language}`)}`}>
                <Icon name="excel" />
                {t('svod.download')}
              </a>
            </div>
          </>
        )}
      </section>
    </div>
  )
}
